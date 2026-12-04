package backend

import (
	"context"
	"errors"
)

func (s *Service) monitorCommand(ctx context.Context, command string, a arguments) (any, error) {
	switch command {
	case "collect_server_snapshot":
		return s.monitor.Snapshot(ctx, a.SessionID)
	case "get_system_info":
		return s.monitor.System(ctx, a.SessionID)
	case "list_processes":
		return s.monitor.Processes(ctx, a.SessionID)
	case "get_process_details":
		return s.monitor.ProcessDetails(ctx, a.SessionID, a.PID)
	case "terminate_process":
		return nil, s.monitor.Terminate(ctx, a.SessionID, a.PID, a.Force)
	case "list_socket_listeners":
		return s.monitor.Listeners(ctx, a.SessionID)
	case "list_socket_connections":
		return s.monitor.Connections(ctx, a.SessionID, a.Protocol, a.AddressFamily, a.LocalPort)
	case "lookup_geo_ip":
		return s.geoip.Lookup(a.IP)
	case "trace_route":
		remote := a.Remote == nil || *a.Remote
		if !remote && a.SessionID != "" {
			lifecycle, cancel, err := s.sessions.Context(ctx, a.SessionID)
			if err != nil {
				if cancel != nil {
					cancel()
				}
				return nil, err
			}
			defer cancel()
			ctx = lifecycle
		}
		return s.monitor.Trace(ctx, a.SessionID, a.Target, remote)
	}
	return nil, errors.New("未知的监控命令")
}
