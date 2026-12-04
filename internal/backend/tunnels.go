package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"funshell/internal/tunnel"
)

const tunnelColumns = "id,connection_id,name,kind,bind_host,bind_port,target_host,target_port,auto_start"

func (s *Service) tunnelProfiles() (profiles []tunnel.Profile, err error) {
	rows, err := s.db.SQL.Query("SELECT " + tunnelColumns + " FROM tunnel_profiles ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	profiles = []tunnel.Profile{}
	for rows.Next() {
		var p tunnel.Profile
		if err := rows.Scan(&p.ID, &p.ConnectionID, &p.Name, &p.Kind, &p.BindHost, &p.BindPort, &p.TargetHost, &p.TargetPort, &p.AutoStart); err != nil {
			return nil, err
		}
		profiles = append(profiles, p)
	}
	return profiles, rows.Err()
}

func (s *Service) tunnelCommand(ctx context.Context, command string, a arguments) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if command == "start_tunnel" || command == "save_tunnel_profile" || command == "delete_tunnel_profile" {
		// Serialize profile mutations with starts without holding the global
		// storage lock. Stop, disconnect, input and status polling stay available.
		select {
		case s.tunnelOps <- struct{}{}:
			defer func() { <-s.tunnelOps }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	switch command {
	case "list_tunnel_profiles":
		return s.tunnelProfiles()
	case "list_tunnel_statuses":
		return s.tunnels.Statuses(), nil
	case "stop_tunnel":
		return nil, s.tunnels.Stop(ctx, a.ProfileID)
	case "delete_tunnel_profile":
		if err := s.tunnels.Stop(ctx, a.ID); err != nil {
			return nil, err
		}
		return nil, s.db.Exec("DELETE FROM tunnel_profiles WHERE id=?", a.ID)
	case "save_tunnel_profile":
		p, err := decode[tunnel.Profile](a.Profile)
		if err != nil {
			return nil, err
		}
		p.ID, p.Name = idOrNew(p.ID), strings.TrimSpace(p.Name)
		if err := p.Validate(); err != nil {
			return nil, err
		}
		// Keep the visible configuration in sync with the actual listener. An
		// edited active profile can be started again with its new destination.
		if err := s.tunnels.Stop(ctx, p.ID); err != nil {
			return nil, err
		}
		err = s.db.Exec(`INSERT INTO tunnel_profiles(`+tunnelColumns+`) VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET connection_id=excluded.connection_id,name=excluded.name,kind=excluded.kind,bind_host=excluded.bind_host,bind_port=excluded.bind_port,target_host=excluded.target_host,target_port=excluded.target_port,auto_start=excluded.auto_start`, p.ID, p.ConnectionID, p.Name, p.Kind, p.BindHost, p.BindPort, p.TargetHost, p.TargetPort, p.AutoStart)
		return p, err
	case "start_tunnel":
		profiles, err := s.tunnelProfiles()
		if err != nil {
			return nil, err
		}
		for _, p := range profiles {
			if p.ID == a.ProfileID {
				return s.tunnels.Start(ctx, p, a.SessionID)
			}
		}
		return nil, errors.New("隧道配置不存在")
	}
	return nil, errors.New("未知的隧道命令")
}

func (s *Service) autoStartTunnels(ctx context.Context, sessionID, connectionID string) []string {
	warnings := []string{}
	profiles, err := s.tunnelProfiles()
	if err != nil {
		return append(warnings, fmt.Sprintf("读取自动启动隧道失败: %v", err))
	}
	for _, p := range profiles {
		if !p.AutoStart || p.ConnectionID != connectionID {
			continue
		}
		_, err := s.tunnelCommand(ctx, "start_tunnel", arguments{ProfileID: p.ID, SessionID: sessionID})
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("自动启动隧道 %s 失败: %v", p.Name, err))
		}
	}
	return warnings
}
