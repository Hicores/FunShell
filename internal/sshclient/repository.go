package sshclient

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"funshell/internal/persistence"
)

type SecretSource interface{ Reveal(string) ([]byte, error) }
type EventSink func(string, any)

type Profile struct {
	ID, Name, Host, Username, AuthMethod                   string
	Port, KeepaliveSeconds, ConnectTimeoutSeconds          int
	SecretID, KeyID, RouteID, StartupCommand, SudoSecretID *string
	Compression, MultiConnectionMode, UseSudo              bool
}

type Candidate struct {
	ID               string  `json:"id"`
	Kind             string  `json:"kind"`
	ProxyID          *string `json:"proxyId"`
	JumpConnectionID *string `json:"jumpConnectionId"`
	Enabled          bool    `json:"enabled"`
}

type route struct {
	auto       bool
	fixed      *string
	candidates []Candidate
}

type proxyProfile struct {
	Host, Kind         string
	Port               int
	Username, SecretID *string
}

type HostKeyInfo struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
}

type HostKeyError struct {
	Info    HostKeyInfo
	Changed bool
}

func (e *HostKeyError) Error() string {
	marker := "HOST_KEY_REQUIRED"
	if e.Changed {
		marker = "HOST_KEY_CHANGED"
	}
	return fmt.Sprintf("%s|%s|%d|%s|%s", marker, e.Info.Host, e.Info.Port, e.Info.Algorithm, e.Info.Fingerprint)
}

type repository struct {
	db      *persistence.Database
	secrets SecretSource
}

func validHost(host string) bool {
	return strings.TrimSpace(host) != "" && len(host) <= 253 && !strings.ContainsAny(host, "|/\\") && !strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func (r repository) profile(ctx context.Context, id string) (Profile, error) {
	var p Profile
	err := r.db.SQL.QueryRowContext(ctx, `SELECT id,name,host,port,username,auth_method,secret_id,key_id,route_id,startup_command,
keepalive_seconds,connect_timeout_seconds,compression,multi_connection_mode,use_sudo,sudo_secret_id FROM connections WHERE id=? AND deleted=0`, id).Scan(
		&p.ID, &p.Name, &p.Host, &p.Port, &p.Username, &p.AuthMethod, &p.SecretID, &p.KeyID, &p.RouteID, &p.StartupCommand,
		&p.KeepaliveSeconds, &p.ConnectTimeoutSeconds, &p.Compression, &p.MultiConnectionMode, &p.UseSudo, &p.SudoSecretID)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errors.New("连接不存在或已删除")
	}
	if err != nil {
		return p, err
	}
	if !validHost(p.Host) || p.Port < 1 || p.Port > 65535 || p.Username == "" || p.ConnectTimeoutSeconds < 1 || p.ConnectTimeoutSeconds > 86400 || p.KeepaliveSeconds < 0 || p.KeepaliveSeconds > 86400 {
		return p, errors.New("保存的 SSH 连接参数无效")
	}
	return p, nil
}

func (r repository) route(ctx context.Context, id string) (route, error) {
	var result route
	var encoded string
	err := r.db.SQL.QueryRowContext(ctx, "SELECT auto_select,fixed_candidate_id,candidates_json FROM route_profiles WHERE id=?", id).Scan(&result.auto, &result.fixed, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return result, errors.New("连接引用的路由不存在")
	}
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal([]byte(encoded), &result.candidates); err != nil {
		return result, errors.New("路由候选配置格式无效")
	}
	return result, nil
}

func (r repository) proxy(ctx context.Context, id string) (proxyProfile, error) {
	var p proxyProfile
	err := r.db.SQL.QueryRowContext(ctx, "SELECT kind,host,port,username,secret_id FROM proxy_profiles WHERE id=?", id).Scan(&p.Kind, &p.Host, &p.Port, &p.Username, &p.SecretID)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errors.New("代理路线引用的代理不存在")
	}
	if err != nil {
		return p, err
	}
	if !validHost(p.Host) || p.Port < 1 || p.Port > 65535 {
		return p, errors.New("保存的代理地址无效")
	}
	return p, nil
}

func (r repository) checkHost(ctx context.Context, info HostKeyInfo) error {
	var fingerprint string
	err := r.db.SQL.QueryRowContext(ctx, "SELECT fingerprint FROM known_hosts WHERE host=? AND port=?", info.Host, info.Port).Scan(&fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return &HostKeyError{Info: info}
	}
	if err != nil {
		return err
	}
	if fingerprint != info.Fingerprint {
		return &HostKeyError{Info: info, Changed: true}
	}
	return nil
}

func (m *Manager) Trust(info HostKeyInfo) error {
	if !validHost(info.Host) || info.Port < 1 || info.Port > 65535 || info.Algorithm == "" || len(info.Algorithm) > 128 || strings.ContainsAny(info.Algorithm, "|\r\n") || !strings.HasPrefix(info.Fingerprint, "SHA256:") {
		return errors.New("主机指纹参数无效")
	}
	digest, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(info.Fingerprint, "SHA256:"))
	if err != nil || len(digest) != 32 {
		return errors.New("主机指纹格式无效")
	}
	return m.repo.db.Exec(`INSERT INTO known_hosts(host,port,algorithm,fingerprint,trusted_at) VALUES(?,?,?,?,?)
ON CONFLICT(host,port) DO UPDATE SET algorithm=excluded.algorithm,fingerprint=excluded.fingerprint,trusted_at=excluded.trusted_at`, info.Host, info.Port, info.Algorithm, info.Fingerprint, persistence.Now())
}
