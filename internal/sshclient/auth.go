package sshclient

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

func (r repository) clientConfig(ctx context.Context, p Profile) (*ssh.ClientConfig, func(), error) {
	config := &ssh.ClientConfig{User: p.Username, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		return r.checkHost(ctx, HostKeyInfo{Host: p.Host, Port: p.Port, Algorithm: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)})
	}}
	// Prefer the already trusted key type across the Rust -> Go migration. A
	// server with several host keys must not appear changed just because the two
	// libraries have different negotiation preference orders.
	var knownAlgorithm string
	err := r.db.SQL.QueryRowContext(ctx, "SELECT algorithm FROM known_hosts WHERE host=? AND port=?", p.Host, p.Port).Scan(&knownAlgorithm)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, func() {}, err
	}
	algorithms := ssh.SupportedAlgorithms().HostKeys
	for _, algorithm := range algorithms {
		if algorithm == knownAlgorithm || (knownAlgorithm == ssh.KeyAlgoRSA && (algorithm == ssh.KeyAlgoRSASHA256 || algorithm == ssh.KeyAlgoRSASHA512)) {
			config.HostKeyAlgorithms = append(config.HostKeyAlgorithms, algorithm)
		}
	}
	for _, algorithm := range algorithms {
		if algorithm != knownAlgorithm && !(knownAlgorithm == ssh.KeyAlgoRSA && (algorithm == ssh.KeyAlgoRSASHA256 || algorithm == ssh.KeyAlgoRSASHA512)) {
			config.HostKeyAlgorithms = append(config.HostKeyAlgorithms, algorithm)
		}
	}
	cleanup := func() {}
	switch p.AuthMethod {
	case "password":
		if p.SecretID == nil {
			return nil, cleanup, errors.New("连接没有保存密码")
		}
		password, err := r.secrets.Reveal(*p.SecretID)
		if err != nil {
			return nil, cleanup, err
		}
		cleanup = func() { clear(password) }
		if !utf8.Valid(password) {
			cleanup()
			return nil, func() {}, errors.New("保存的密码不是有效 UTF-8")
		}
		config.Auth = []ssh.AuthMethod{
			ssh.PasswordCallback(func() (string, error) { return string(password), ctx.Err() }),
			ssh.KeyboardInteractive(func(_ string, _ string, questions []string, echoes []bool) ([]string, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if len(questions) > 8 || len(questions) != len(echoes) {
					return nil, errors.New("SSH 交互认证请求无效")
				}
				answers := make([]string, len(questions))
				for i := range questions {
					if echoes[i] {
						return nil, errors.New("SSH 交互认证要求额外信息")
					}
					answers[i] = string(password)
				}
				return answers, nil
			}),
		}
	case "public_key":
		if p.KeyID == nil {
			return nil, cleanup, errors.New("连接没有选择私钥")
		}
		var secretID string
		if err := r.db.SQL.QueryRowContext(ctx, "SELECT secret_id FROM key_profiles WHERE id=?", *p.KeyID).Scan(&secretID); err != nil {
			return nil, cleanup, errors.New("所选私钥不存在")
		}
		encoded, err := r.secrets.Reveal(secretID)
		if err != nil {
			return nil, cleanup, err
		}
		defer clear(encoded)
		var stored struct {
			PrivateKey string  `json:"privateKey"`
			Passphrase *string `json:"passphrase"`
		}
		if err := json.Unmarshal(encoded, &stored); err != nil {
			return nil, cleanup, errors.New("保存的私钥格式无效")
		}
		keyBytes := []byte(stored.PrivateKey)
		defer clear(keyBytes)
		var signer ssh.Signer
		if stored.Passphrase != nil && *stored.Passphrase != "" {
			passphrase := []byte(*stored.Passphrase)
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, passphrase)
			clear(passphrase)
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, cleanup, errors.New("私钥解析失败，请检查格式和口令")
		}
		config.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	default:
		return nil, cleanup, errors.New("不支持的 SSH 认证方式")
	}
	return config, cleanup, nil
}
