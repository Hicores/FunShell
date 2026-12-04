package backend

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
)

type presetInput struct {
	ID        string   `json:"id"`
	Scope     string   `json:"scope"`
	ScopeID   *string  `json:"scopeId"`
	Name      string   `json:"name"`
	Command   string   `json:"command"`
	Tags      []string `json:"tags"`
	SortOrder int      `json:"sortOrder"`
}

type tunnelInput struct {
	ID           string  `json:"id"`
	ConnectionID string  `json:"connectionId"`
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	BindHost     string  `json:"bindHost"`
	BindPort     int     `json:"bindPort"`
	TargetHost   *string `json:"targetHost"`
	TargetPort   *int    `json:"targetPort"`
	AutoStart    bool    `json:"autoStart"`
}

func (s *Service) records(command string, a arguments) (any, error) {
	switch command {
	case "list_command_history":
		limit := a.Limit
		if limit == 0 {
			limit = 300
		}
		if limit < 1 || limit > 1000 {
			return nil, errors.New("历史条数必须在 1 到 1000 之间")
		}
		return s.db.Query(`SELECT id,connection_id,command,favorite,executed_at FROM command_history
WHERE (? IS NULL OR connection_id=?) AND command LIKE ? AND NOT EXISTS (
SELECT 1 FROM command_history AS newer WHERE newer.connection_id IS command_history.connection_id
AND newer.command=command_history.command AND (newer.executed_at>command_history.executed_at
OR (newer.executed_at=command_history.executed_at AND newer.id>command_history.id)))
ORDER BY executed_at DESC,id DESC LIMIT ?`, a.ConnectionID, a.ConnectionID, "%"+a.Search+"%", limit)
	case "record_command_history":
		return nil, s.recordHistory(a.ConnectionID, a.Command)
	case "set_command_favorite":
		return nil, s.db.Exec("UPDATE command_history SET favorite=? WHERE id=?", a.Favorite, a.ID)
	case "clear_command_history":
		return nil, s.db.Exec("DELETE FROM command_history WHERE favorite=0 AND (? IS NULL OR connection_id=?)", a.ConnectionID, a.ConnectionID)
	case "list_command_presets":
		return s.db.Query("SELECT id,scope,scope_id,name,command,tags_json,sort_order FROM command_presets ORDER BY sort_order,name")
	case "save_command_preset":
		input, err := decode[presetInput](a.Preset)
		if err != nil {
			return nil, err
		}
		input.ID, input.Name = idOrNew(input.ID), strings.TrimSpace(input.Name)
		if input.Name == "" || strings.TrimSpace(input.Command) == "" || !slices.Contains([]string{"global", "folder", "connection"}, input.Scope) {
			return nil, errors.New("命令名称、内容或作用范围无效")
		}
		if input.Tags == nil {
			input.Tags = []string{}
		}
		tags, err := json.Marshal(input.Tags)
		if err != nil {
			return nil, err
		}
		err = s.db.Exec(`INSERT INTO command_presets(id,scope,scope_id,name,command,tags_json,sort_order) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET scope=excluded.scope,scope_id=excluded.scope_id,name=excluded.name,command=excluded.command,tags_json=excluded.tags_json,sort_order=excluded.sort_order`, input.ID, input.Scope, input.ScopeID, input.Name, input.Command, string(tags), input.SortOrder)
		return input, err
	case "delete_command_preset":
		return nil, s.db.Exec("DELETE FROM command_presets WHERE id=?", a.ID)
	case "list_tunnel_profiles":
		return s.db.Query("SELECT id,connection_id,name,kind,bind_host,bind_port,target_host,target_port,auto_start FROM tunnel_profiles ORDER BY name")
	case "save_tunnel_profile":
		input, err := decode[tunnelInput](a.Profile)
		if err != nil {
			return nil, err
		}
		input.ID, input.Name = idOrNew(input.ID), strings.TrimSpace(input.Name)
		if input.Name == "" || input.ConnectionID == "" || strings.TrimSpace(input.BindHost) == "" || input.BindPort < 0 || input.BindPort > 65535 || !slices.Contains([]string{"local", "remote", "dynamic"}, input.Kind) {
			return nil, errors.New("隧道名称、连接、绑定地址或类型无效")
		}
		if input.Kind != "dynamic" && (input.TargetHost == nil || strings.TrimSpace(*input.TargetHost) == "" || input.TargetPort == nil || *input.TargetPort < 1 || *input.TargetPort > 65535) {
			return nil, errors.New("隧道目标主机或端口无效")
		}
		err = s.db.Exec(`INSERT INTO tunnel_profiles(id,connection_id,name,kind,bind_host,bind_port,target_host,target_port,auto_start) VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET connection_id=excluded.connection_id,name=excluded.name,kind=excluded.kind,bind_host=excluded.bind_host,bind_port=excluded.bind_port,target_host=excluded.target_host,target_port=excluded.target_port,auto_start=excluded.auto_start`, input.ID, input.ConnectionID, input.Name, input.Kind, input.BindHost, input.BindPort, input.TargetHost, input.TargetPort, input.AutoStart)
		return input, err
	case "delete_tunnel_profile":
		return nil, s.db.Exec("DELETE FROM tunnel_profiles WHERE id=?", a.ID)
	case "list_transfer_history":
		return s.db.Query("SELECT session_id,task_id,direction,source,destination,transferred,total,state,updated_at,viewed FROM transfer_history ORDER BY updated_at DESC LIMIT 500")
	case "mark_transfer_history_viewed":
		return nil, s.db.Exec("UPDATE transfer_history SET viewed=1 WHERE viewed=0")
	case "clear_transfer_history":
		return nil, s.db.Exec("DELETE FROM transfer_history WHERE state<>'running'")
	}
	return nil, errors.New("未知的历史或配置命令")
}

func (s *Service) recordHistory(connectionID *string, command string) error {
	command = strings.TrimRightFunc(strings.ReplaceAll(strings.ReplaceAll(command, "\r\n", "\n"), "\r", "\n"), unicode.IsSpace)
	if strings.TrimSpace(command) == "" {
		return nil
	}
	return s.db.Transaction(func(tx *sql.Tx) error {
		// Windows can report the same clock tick for consecutive commands. Keep
		// recency strictly increasing even when a repeated command keeps its UUID.
		var latest sql.NullString
		if err := tx.QueryRow("SELECT MAX(executed_at) FROM command_history").Scan(&latest); err != nil {
			return err
		}
		now := time.Now().UTC()
		if previous, err := time.Parse(time.RFC3339Nano, latest.String); err == nil && !now.After(previous) {
			now = previous.Add(time.Nanosecond)
		}
		executedAt := now.Format("2006-01-02T15:04:05.000000000Z")
		var existing string
		err := tx.QueryRow("SELECT id FROM command_history WHERE connection_id IS ? AND command=? ORDER BY executed_at DESC,id DESC LIMIT 1", connectionID, command).Scan(&existing)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existing != "" {
			if _, err := tx.Exec("UPDATE command_history SET executed_at=? WHERE id=?", executedAt, existing); err != nil {
				return err
			}
			_, err = tx.Exec("DELETE FROM command_history WHERE connection_id IS ? AND command=? AND id<>?", connectionID, command, existing)
			return err
		}
		if _, err := tx.Exec("INSERT INTO command_history(id,connection_id,command,favorite,executed_at) VALUES(?,?,?,0,?)", idOrNew(""), connectionID, command, executedAt); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM command_history WHERE favorite=0 AND id IN (
SELECT id FROM command_history WHERE connection_id IS ? ORDER BY executed_at DESC,id DESC LIMIT -1 OFFSET 1000)`, connectionID)
		return err
	})
}
