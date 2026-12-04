package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"unicode"

	"funshell/internal/sshclient"
)

func (s *Service) sessionCommand(ctx context.Context, command string, a arguments) (any, error) {
	switch command {
	case "trust_host_key":
		if a.Info == nil {
			return nil, errors.New("缺少主机指纹参数")
		}
		return nil, s.sessions.Trust(*a.Info)
	case "connect_session":
		if a.ConnectionID == nil {
			return nil, errors.New("缺少连接标识")
		}
		columns, rows := 120, 32
		if a.Columns != nil {
			columns = *a.Columns
		}
		if a.Rows != nil {
			rows = *a.Rows
		}
		descriptor, err := s.sessions.Connect(ctx, *a.ConnectionID, a.RequestedSessionID, columns, rows)
		if err == nil && descriptor.State == "connected" {
			descriptor.Warnings = append(descriptor.Warnings, s.autoStartTunnels(ctx, descriptor.ID, *a.ConnectionID)...)
		}
		return descriptor, err
	case "disconnect_session":
		return nil, s.sessions.Disconnect(a.SessionID)
	case "activate_terminal_output":
		return nil, s.sessions.Activate(a.SessionID)
	case "send_terminal_input":
		if len(a.DataBase64) > base64.StdEncoding.EncodedLen(1024*1024) {
			return nil, errors.New("单次终端输入不能超过 1 MiB")
		}
		data, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return nil, errors.New("终端输入编码无效")
		}
		return nil, s.sessions.Input(a.SessionID, data)
	case "resize_terminal":
		if a.Columns == nil || a.Rows == nil {
			return nil, errors.New("缺少终端行列数")
		}
		return nil, s.sessions.Resize(a.SessionID, *a.Columns, *a.Rows)
	case "submit_terminal_command", "execute_command":
		text := a.Command
		if len(text) > 1024*1024 {
			return nil, errors.New("单次命令不能超过 1 MiB")
		}
		if command == "submit_terminal_command" {
			text = strings.TrimRightFunc(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), unicode.IsSpace)
		}
		connectionID, err := s.sessions.ConnectionID(a.SessionID)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) != "" {
			if err := s.recordHistory(&connectionID, text); err != nil {
				return nil, err
			}
		}
		if command == "execute_command" {
			return s.sessions.Execute(ctx, a.SessionID, sshclient.TerminalRole, text, false)
		}
		if strings.TrimSpace(text) == "" {
			return nil, nil
		}
		return nil, s.sessions.Input(a.SessionID, []byte(text+"\n"))
	case "measure_session_latency":
		return s.sessions.Latency(ctx, a.SessionID)
	}
	return nil, errors.New("未知的会话命令")
}
