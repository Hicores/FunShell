package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"funshell/internal/persistence"
	"funshell/internal/portable"
	"funshell/internal/security"
)

// Service exposes only Invoke to the WebView. Database handles, vault keys,
// credential decryption, and internal helpers are never bound as IPC methods.
type Service struct {
	mu       sync.Mutex
	closed   bool
	paths    portable.Paths
	db       *persistence.Database
	settings *portable.SettingsStore
	vault    *security.Vault
}

func Open(paths portable.Paths) (*Service, error) {
	settings, err := portable.LoadSettings(paths.Settings)
	if err != nil {
		return nil, err
	}
	db, err := persistence.Open(paths.Database)
	if err != nil {
		return nil, err
	}
	vault, err := security.NewVault(db)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Service{paths: paths, db: db, settings: settings, vault: vault}, nil
}

// ServiceShutdown is a Wails lifecycle method, excluded from frontend bindings.
func (s *Service) ServiceShutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.vault.Lock()
	return s.db.Close()
}

type arguments struct {
	IncludeDeleted bool               `json:"includeDeleted"`
	ID             string             `json:"id"`
	Deleted        *bool              `json:"deleted"`
	FolderID       *string            `json:"folderId"`
	FolderIDs      []string           `json:"folderIds"`
	Input          json.RawMessage    `json:"input"`
	Folder         json.RawMessage    `json:"folder"`
	Route          json.RawMessage    `json:"route"`
	Preset         json.RawMessage    `json:"preset"`
	Profile        json.RawMessage    `json:"profile"`
	Settings       *portable.Settings `json:"settings"`
	Key            string             `json:"key"`
	Direction      string             `json:"direction"`
	Theme          string             `json:"theme"`
	Password       string             `json:"password"`
	Mode           string             `json:"mode"`
	ConnectionID   *string            `json:"connectionId"`
	Search         string             `json:"search"`
	Limit          int                `json:"limit"`
	Command        string             `json:"command"`
	Favorite       bool               `json:"favorite"`
	Name           string             `json:"name"`
	PrivateKey     string             `json:"privateKey"`
	Passphrase     *string            `json:"passphrase"`
	Path           string             `json:"path"`
	Algorithm      string             `json:"algorithm"`
}

func decode[T any](raw json.RawMessage) (T, error) {
	var value T
	if len(raw) == 0 || string(raw) == "null" {
		return value, errors.New("缺少必要的命令参数")
	}
	err := json.Unmarshal(raw, &value)
	if err != nil {
		// JSON decoding errors must not echo credential-bearing input.
		return value, errors.New("命令参数格式错误")
	}
	return value, nil
}

func (s *Service) Invoke(command string, raw json.RawMessage) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("程序正在关闭")
	}
	var a arguments
	if len(raw) != 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, errors.New("命令参数格式错误")
		}
	}
	switch command {
	case "health":
		return "ok", nil
	case "get_runtime_paths":
		return s.paths, nil
	case "get_settings":
		return s.settings.Get(), nil
	case "save_settings":
		if a.Settings == nil {
			return nil, errors.New("缺少设置")
		}
		return s.settings.Save(*a.Settings)
	case "save_quick_connection_collapsed_folders":
		return s.settings.SaveCollapsedFolders(a.FolderIDs)
	case "save_process_sort":
		return s.settings.Update(func(v *portable.Settings) { v.ProcessSortKey, v.ProcessSortDirection = a.Key, a.Direction })
	case "save_theme":
		return s.settings.Update(func(v *portable.Settings) { v.Theme = a.Theme })
	case "vault_status":
		return s.vault.Status()
	case "initialize_master_vault":
		return nil, s.vault.Initialize(a.Password)
	case "unlock_master_vault":
		return nil, s.vault.Unlock(a.Password)
	case "lock_master_vault":
		s.vault.Lock()
		return nil, nil
	case "change_vault_mode":
		return nil, s.vault.ChangeMode(a.Mode, a.Password)
	case "list_connections", "save_connection", "delete_connection", "move_connection", "list_folders", "save_folder", "delete_folder", "list_proxies", "save_proxy", "list_routes", "save_route":
		return s.connections(command, a)
	case "list_keys", "import_private_key", "import_private_key_file", "generate_private_key", "delete_key":
		return s.keys(command, a)
	case "list_command_history", "record_command_history", "set_command_favorite", "clear_command_history", "list_command_presets", "save_command_preset", "delete_command_preset", "list_tunnel_profiles", "save_tunnel_profile", "delete_tunnel_profile", "list_transfer_history", "mark_transfer_history_viewed", "clear_transfer_history":
		return s.records(command, a)
	case "list_tunnel_statuses":
		return []any{}, nil // No runtime tunnel can exist before SSH is migrated.
	default:
		return nil, fmt.Errorf("Go 后端尚未迁移此功能: %s", command)
	}
}
