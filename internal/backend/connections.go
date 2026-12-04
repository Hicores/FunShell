package backend

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"funshell/internal/persistence"
	"funshell/internal/security"
	"github.com/google/uuid"
)

const connectionColumns = `id,folder_id,name,host,port,username,auth_method,secret_id,key_id,route_id,startup_command,
keepalive_seconds,connect_timeout_seconds,compression,auto_reconnect,max_reconnect_attempts,multi_connection_mode,
use_sudo,sudo_secret_id,sort_order,deleted,created_at,updated_at`

type connectionInput struct {
	ID                    string  `json:"id"`
	FolderID              *string `json:"folderId"`
	Name                  string  `json:"name"`
	Host                  string  `json:"host"`
	Port                  int     `json:"port"`
	Username              string  `json:"username"`
	AuthMethod            string  `json:"authMethod"`
	Password              *string `json:"password"`
	KeyID                 *string `json:"keyId"`
	RouteID               *string `json:"routeId"`
	StartupCommand        *string `json:"startupCommand"`
	KeepaliveSeconds      *int    `json:"keepaliveSeconds"`
	ConnectTimeoutSeconds *int    `json:"connectTimeoutSeconds"`
	Compression           bool    `json:"compression"`
	AutoReconnect         bool    `json:"autoReconnect"`
	MaxReconnectAttempts  int     `json:"maxReconnectAttempts"`
	MultiConnectionMode   bool    `json:"multiConnectionMode"`
	UseSudo               bool    `json:"useSudo"`
	SudoPassword          *string `json:"sudoPassword"`
	SortOrder             int     `json:"sortOrder"`
}

type folderInput struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parentId"`
	Name      string  `json:"name"`
	SortOrder int     `json:"sortOrder"`
	Deleted   bool    `json:"deleted"`
}

type proxyInput struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username *string `json:"username"`
	Password *string `json:"password"`
}

type routeCandidate struct {
	ID               string  `json:"id"`
	Kind             string  `json:"kind"`
	ProxyID          *string `json:"proxyId"`
	JumpConnectionID *string `json:"jumpConnectionId"`
	Enabled          bool    `json:"enabled"`
}

type routeInput struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	AutoSelect       bool             `json:"autoSelect"`
	FixedCandidateID *string          `json:"fixedCandidateId"`
	Candidates       []routeCandidate `json:"candidates"`
}

func idOrNew(id string) string {
	if id == "" {
		return uuid.NewString()
	}
	return id
}

func deletion(a arguments) bool { return a.Deleted == nil || *a.Deleted }

func (s *Service) optionalPassword(password *string, existing, kind string) (*security.Secret, error) {
	if password == nil || *password == "" {
		return nil, nil
	}
	plaintext := []byte(*password)
	defer clear(plaintext)
	record, err := s.vault.Encrypt(existing, kind, plaintext)
	return &record, err
}

func (s *Service) connections(command string, a arguments) (any, error) {
	switch command {
	case "list_connections":
		return s.db.Query("SELECT "+connectionColumns+" FROM connections WHERE (?=1 OR deleted=0) ORDER BY sort_order,name COLLATE NOCASE", a.IncludeDeleted)
	case "save_connection":
		input, err := decode[connectionInput](a.Input)
		if err != nil {
			return nil, err
		}
		return s.saveConnection(input)
	case "delete_connection":
		return nil, s.db.Exec("UPDATE connections SET deleted=?,updated_at=? WHERE id=?", deletion(a), persistence.Now(), a.ID)
	case "move_connection":
		return nil, s.db.Transaction(func(tx *sql.Tx) error {
			if a.FolderID != nil {
				var exists bool
				if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM folders WHERE id=? AND deleted=0)", a.FolderID).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return errors.New("目标目录不存在或已删除")
				}
			}
			result, err := tx.Exec("UPDATE connections SET folder_id=?,updated_at=? WHERE id=? AND deleted=0", a.FolderID, persistence.Now(), a.ID)
			if err != nil {
				return err
			}
			if count, _ := result.RowsAffected(); count == 0 {
				return errors.New("连接不存在或已删除")
			}
			return nil
		})
	case "list_folders":
		return s.db.Query("SELECT id,parent_id,name,sort_order,deleted FROM folders WHERE (?=1 OR deleted=0) ORDER BY sort_order,name COLLATE NOCASE", a.IncludeDeleted)
	case "save_folder":
		input, err := decode[folderInput](a.Folder)
		if err != nil {
			return nil, err
		}
		input.ID, input.Name = idOrNew(input.ID), strings.TrimSpace(input.Name)
		if input.Name == "" || (input.ParentID != nil && *input.ParentID == input.ID) {
			return nil, errors.New("目录名称不能为空，且不能以自身为父目录")
		}
		err = s.db.Exec(`INSERT INTO folders(id,parent_id,name,sort_order,deleted) VALUES(?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET parent_id=excluded.parent_id,name=excluded.name,sort_order=excluded.sort_order,deleted=excluded.deleted`, input.ID, input.ParentID, input.Name, input.SortOrder, input.Deleted)
		return input, err
	case "delete_folder":
		return nil, s.db.Transaction(func(tx *sql.Tx) error {
			if _, err := tx.Exec("UPDATE folders SET deleted=? WHERE id=?", deletion(a), a.ID); err != nil {
				return err
			}
			_, err := tx.Exec("UPDATE connections SET deleted=? WHERE folder_id=?", deletion(a), a.ID)
			return err
		})
	case "list_proxies":
		return s.db.Query("SELECT id,name,kind,host,port,username,secret_id FROM proxy_profiles ORDER BY name")
	case "save_proxy":
		input, err := decode[proxyInput](a.Input)
		if err != nil {
			return nil, err
		}
		input.ID, input.Name, input.Host = idOrNew(input.ID), strings.TrimSpace(input.Name), strings.TrimSpace(input.Host)
		if input.Name == "" || input.Host == "" || input.Port < 1 || input.Port > 65535 || !slices.Contains([]string{"http_connect", "socks5"}, input.Kind) {
			return nil, errors.New("代理名称、主机、端口或类型无效")
		}
		record, err := s.optionalPassword(input.Password, "", "proxy_password")
		if err != nil {
			return nil, err
		}
		var secretID any
		if record != nil {
			secretID = record.ID
		}
		err = s.db.Transaction(func(tx *sql.Tx) error {
			if record != nil {
				if err := security.SaveSecret(tx, *record); err != nil {
					return err
				}
			}
			_, err := tx.Exec(`INSERT INTO proxy_profiles(id,name,kind,host,port,username,secret_id) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET name=excluded.name,kind=excluded.kind,host=excluded.host,port=excluded.port,username=excluded.username,secret_id=COALESCE(excluded.secret_id,proxy_profiles.secret_id)`, input.ID, input.Name, input.Kind, input.Host, input.Port, input.Username, secretID)
			return err
		})
		if err != nil {
			return nil, err
		}
		return s.db.One("SELECT id,name,kind,host,port,username,secret_id FROM proxy_profiles WHERE id=?", input.ID)
	case "list_routes":
		return s.db.Query("SELECT id,name,auto_select,fixed_candidate_id,candidates_json FROM route_profiles ORDER BY name")
	case "save_route":
		input, err := decode[routeInput](a.Route)
		if err != nil {
			return nil, err
		}
		input.ID, input.Name = idOrNew(input.ID), strings.TrimSpace(input.Name)
		if input.Name == "" || len(input.Candidates) == 0 {
			return nil, errors.New("路由名称和候选路线不能为空")
		}
		for _, candidate := range input.Candidates {
			if !slices.Contains([]string{"direct", "proxy", "jump_host"}, candidate.Kind) {
				return nil, errors.New("无效的候选路线类型")
			}
		}
		candidates, err := json.Marshal(input.Candidates)
		if err != nil {
			return nil, err
		}
		err = s.db.Exec(`INSERT INTO route_profiles(id,name,auto_select,fixed_candidate_id,candidates_json) VALUES(?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET name=excluded.name,auto_select=excluded.auto_select,fixed_candidate_id=excluded.fixed_candidate_id,candidates_json=excluded.candidates_json`, input.ID, input.Name, input.AutoSelect, input.FixedCandidateID, string(candidates))
		return input, err
	}
	return nil, errors.New("未知的连接配置命令")
}

func (s *Service) saveConnection(input connectionInput) (any, error) {
	input.ID, input.Name, input.Host, input.Username = idOrNew(input.ID), strings.TrimSpace(input.Name), strings.TrimSpace(input.Host), strings.TrimSpace(input.Username)
	if input.Name == "" || input.Host == "" || input.Username == "" || input.Port < 1 || input.Port > 65535 || !slices.Contains([]string{"password", "public_key"}, input.AuthMethod) || input.MaxReconnectAttempts < 0 {
		return nil, errors.New("连接名称、主机、用户名、端口或认证方式无效")
	}
	keepalive, timeout := 30, 10
	if input.KeepaliveSeconds != nil {
		keepalive = *input.KeepaliveSeconds
	}
	if input.ConnectTimeoutSeconds != nil {
		timeout = *input.ConnectTimeoutSeconds
	}
	if keepalive < 0 || timeout < 1 || keepalive > 86400 || timeout > 86400 {
		return nil, errors.New("连接超时或保活间隔无效")
	}
	var oldSecret, oldSudo sql.NullString
	err := s.db.SQL.QueryRow("SELECT secret_id,sudo_secret_id FROM connections WHERE id=?", input.ID).Scan(&oldSecret, &oldSudo)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	secret, err := s.optionalPassword(input.Password, oldSecret.String, "ssh_password")
	if err != nil {
		return nil, err
	}
	sudo, err := s.optionalPassword(input.SudoPassword, oldSudo.String, "sudo_password")
	if err != nil {
		return nil, err
	}
	var secretID, sudoID any
	if secret != nil {
		secretID = secret.ID
	}
	if sudo != nil {
		sudoID = sudo.ID
	}
	now := persistence.Now()
	err = s.db.Transaction(func(tx *sql.Tx) error {
		for _, record := range []*security.Secret{secret, sudo} {
			if record != nil {
				if err := security.SaveSecret(tx, *record); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(`INSERT INTO connections (`+connectionColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?)
ON CONFLICT(id) DO UPDATE SET folder_id=excluded.folder_id,name=excluded.name,host=excluded.host,port=excluded.port,
username=excluded.username,auth_method=excluded.auth_method,secret_id=COALESCE(excluded.secret_id,connections.secret_id),
key_id=excluded.key_id,route_id=excluded.route_id,startup_command=excluded.startup_command,keepalive_seconds=excluded.keepalive_seconds,
connect_timeout_seconds=excluded.connect_timeout_seconds,compression=excluded.compression,auto_reconnect=excluded.auto_reconnect,
max_reconnect_attempts=excluded.max_reconnect_attempts,multi_connection_mode=excluded.multi_connection_mode,use_sudo=excluded.use_sudo,
sudo_secret_id=COALESCE(excluded.sudo_secret_id,connections.sudo_secret_id),sort_order=excluded.sort_order,deleted=0,updated_at=excluded.updated_at`,
			input.ID, input.FolderID, input.Name, input.Host, input.Port, input.Username, input.AuthMethod, secretID, input.KeyID, input.RouteID, input.StartupCommand,
			keepalive, timeout, input.Compression, input.AutoReconnect, input.MaxReconnectAttempts, input.MultiConnectionMode, input.UseSudo, sudoID, input.SortOrder, now, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.db.One("SELECT "+connectionColumns+" FROM connections WHERE id=?", input.ID)
}
