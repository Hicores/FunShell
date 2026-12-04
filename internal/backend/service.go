package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"funshell/internal/filetransfer"
	"funshell/internal/geoip"
	"funshell/internal/monitor"
	"funshell/internal/persistence"
	"funshell/internal/portable"
	"funshell/internal/remotefiles"
	"funshell/internal/security"
	"funshell/internal/sshclient"
	"funshell/internal/tunnel"
)

// Service exposes only Invoke to the WebView. Database handles, vault keys,
// credential decryption, and internal helpers are never bound as IPC methods.
type Service struct {
	mu          sync.Mutex
	storage     sync.Mutex
	operations  sync.WaitGroup
	shutdown    sync.Once
	shutdownErr error
	closed      bool
	paths       portable.Paths
	db          *persistence.Database
	settings    *portable.SettingsStore
	vault       *security.Vault
	sessions    *sshclient.Manager
	files       remotefiles.Service
	transfers   *filetransfer.Manager
	tunnels     *tunnel.Manager
	tunnelOps   chan struct{}
	monitor     monitor.Service
	geoip       *geoip.Service
	ctx         context.Context
	cancel      context.CancelFunc
}

func Open(paths portable.Paths, emitters ...sshclient.EventSink) (*Service, error) {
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
	var emit sshclient.EventSink
	if len(emitters) > 0 {
		emit = emitters[0]
	}
	sessions := sshclient.NewManager(db, vault, emit)
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{paths: paths, db: db, settings: settings, vault: vault, sessions: sessions, files: remotefiles.Service{SSH: sessions}, transfers: filetransfer.New(sessions, db, emit), tunnels: tunnel.New(sessions), tunnelOps: make(chan struct{}, 1), monitor: monitor.Service{SSH: sessions}, geoip: geoip.New(paths.Config, func() bool { return settings.Get().GeoIPEnabled }), ctx: ctx, cancel: cancel}, nil
}

// ServiceShutdown is a Wails lifecycle method, excluded from frontend bindings.
func (s *Service) ServiceShutdown() error {
	s.shutdown.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		s.tunnels.CancelAll()
		s.sessions.Close()
		s.tunnels.Close()
		s.operations.Wait()
		s.vault.Lock()
		s.shutdownErr = s.db.Close()
	})
	return s.shutdownErr
}

type arguments struct {
	IncludeDeleted     bool                   `json:"includeDeleted"`
	ID                 string                 `json:"id"`
	Deleted            *bool                  `json:"deleted"`
	FolderID           *string                `json:"folderId"`
	FolderIDs          []string               `json:"folderIds"`
	Input              json.RawMessage        `json:"input"`
	Folder             json.RawMessage        `json:"folder"`
	Route              json.RawMessage        `json:"route"`
	Preset             json.RawMessage        `json:"preset"`
	Profile            json.RawMessage        `json:"profile"`
	ProfileID          string                 `json:"profileId"`
	Settings           *portable.Settings     `json:"settings"`
	Key                string                 `json:"key"`
	Direction          string                 `json:"direction"`
	Theme              string                 `json:"theme"`
	Password           string                 `json:"password"`
	Mode               json.RawMessage        `json:"mode"`
	ConnectionID       *string                `json:"connectionId"`
	Search             string                 `json:"search"`
	Limit              int                    `json:"limit"`
	Command            string                 `json:"command"`
	Favorite           bool                   `json:"favorite"`
	Name               string                 `json:"name"`
	PrivateKey         string                 `json:"privateKey"`
	Passphrase         *string                `json:"passphrase"`
	Path               string                 `json:"path"`
	Algorithm          string                 `json:"algorithm"`
	SessionID          string                 `json:"sessionId"`
	RequestedSessionID string                 `json:"requestedSessionId"`
	Columns            *int                   `json:"columns"`
	Rows               *int                   `json:"rows"`
	DataBase64         string                 `json:"dataBase64"`
	Info               *sshclient.HostKeyInfo `json:"info"`
	From               string                 `json:"from"`
	To                 string                 `json:"to"`
	Content            string                 `json:"content"`
	Directory          bool                   `json:"directory"`
	Recursive          bool                   `json:"recursive"`
	Owner              string                 `json:"owner"`
	Group              string                 `json:"group"`
	SourcePath         string                 `json:"sourcePath"`
	ArchivePath        string                 `json:"archivePath"`
	DestinationPath    string                 `json:"destinationPath"`
	LocalPath          string                 `json:"localPath"`
	RemotePath         string                 `json:"remotePath"`
	TaskID             string                 `json:"taskId"`
	Confirmed          bool                   `json:"confirmed"`
	PID                uint32                 `json:"pid"`
	Force              bool                   `json:"force"`
	Protocol           string                 `json:"protocol"`
	AddressFamily      string                 `json:"addressFamily"`
	LocalPort          uint16                 `json:"localPort"`
	Target             string                 `json:"target"`
	Remote             *bool                  `json:"remote"`
	IP                 string                 `json:"ip"`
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
	return s.InvokeContext(context.Background(), command, raw)
}

func (s *Service) InvokeContext(ctx context.Context, command string, raw json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("程序正在关闭")
	}
	s.operations.Add(1)
	s.mu.Unlock()
	defer s.operations.Done()
	operation, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	ctx = operation
	var a arguments
	if len(raw) != 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, errors.New("命令参数格式错误")
		}
	}
	// Network waits must never hold the configuration lock: disconnect and input
	// must keep working while another session connects or executes a command.
	switch command {
	case "trust_host_key", "connect_session", "disconnect_session", "send_terminal_input", "submit_terminal_command", "resize_terminal", "execute_command", "activate_terminal_output", "measure_session_latency":
		return s.sessionCommand(ctx, command, a)
	case "list_remote_files", "list_remote_identities", "read_remote_text", "write_remote_text", "create_remote_file", "create_remote_directory", "rename_remote_path", "delete_remote_path", "chmod_remote_path", "chown_remote_path", "create_remote_archive", "extract_remote_archive", "upload_remote_file", "download_remote_file", "upload_remote_directory", "inspect_local_upload", "cancel_file_transfer", "open_remote_file":
		return s.fileCommand(ctx, command, a)
	case "collect_server_snapshot", "get_system_info", "list_processes", "get_process_details", "terminate_process", "list_socket_listeners", "list_socket_connections", "trace_route", "lookup_geo_ip":
		return s.monitorCommand(ctx, command, a)
	case "list_tunnel_profiles", "save_tunnel_profile", "delete_tunnel_profile", "start_tunnel", "stop_tunnel", "list_tunnel_statuses":
		return s.tunnelCommand(ctx, command, a)
	}
	s.storage.Lock()
	defer s.storage.Unlock()
	switch command {
	case "get_backend_capabilities":
		return map[string]bool{"ssh": true, "monitor": true, "files": true, "tunnels": true, "sshCompression": false}, nil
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
		mode, err := decode[string](a.Mode)
		if err != nil {
			return nil, err
		}
		return nil, s.vault.ChangeMode(mode, a.Password)
	case "list_connections", "save_connection", "delete_connection", "move_connection", "list_folders", "save_folder", "delete_folder", "list_proxies", "save_proxy", "list_routes", "save_route":
		return s.connections(command, a)
	case "list_keys", "import_private_key", "import_private_key_file", "generate_private_key", "delete_key":
		return s.keys(command, a)
	case "list_command_history", "record_command_history", "set_command_favorite", "clear_command_history", "list_command_presets", "save_command_preset", "delete_command_preset", "list_transfer_history", "mark_transfer_history_viewed", "clear_transfer_history":
		return s.records(command, a)
	default:
		return nil, fmt.Errorf("Go 后端尚未迁移此功能: %s", command)
	}
}
