package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"funshell/internal/monitor"
	"funshell/internal/persistence"
	"funshell/internal/sshclient"
)

func TestDockerMonitoring(t *testing.T) {
	if os.Getenv("FUNSHELL_DOCKER_SSH") != "1" {
		t.Skip("run scripts/test-go-ssh.ps1")
	}
	for _, fixture := range []struct {
		name string
		port int
		sudo bool
	}{{"debian", 2222, false}, {"alpine", 2223, false}, {"rocky", 2224, false}, {"sudo", 2222, true}} {
		t.Run(fixture.name, func(t *testing.T) {
			s := testService(t)
			user, password := "root", "FunShellTest!234"
			if fixture.sudo {
				user, password = "funshellsudo", "FunShellSudo!234"
			}
			profile := call(t, s, "save_connection", map[string]any{"input": map[string]any{"name": "Monitor fixture", "host": "127.0.0.1", "port": fixture.port, "username": user, "authMethod": "password", "password": password, "useSudo": fixture.sudo, "multiConnectionMode": true, "connectTimeoutSeconds": 5}}).(persistence.Row)
			request, _ := json.Marshal(map[string]any{"connectionId": profile["id"], "requestedSessionId": "monitor"})
			_, err := s.Invoke("connect_session", request)
			var pending *sshclient.HostKeyError
			if errors.As(err, &pending) {
				call(t, s, "trust_host_key", map[string]any{"info": pending.Info})
				_, err = s.Invoke("connect_session", request)
			}
			if err != nil {
				t.Fatal(err)
			}
			invoke := func(command string, args map[string]any) any {
				if args == nil {
					args = map[string]any{}
				}
				args["sessionId"] = "monitor"
				return call(t, s, command, args)
			}
			snapshot := invoke("collect_server_snapshot", nil).(monitor.Snapshot)
			if snapshot.MemoryTotal == 0 || snapshot.UptimeSeconds == 0 || len(snapshot.Interfaces) == 0 || len(snapshot.Filesystems) == 0 || len(snapshot.TopProcesses) == 0 {
				t.Fatalf("incomplete snapshot: %+v", snapshot)
			}
			if snapshot.CPUPercent < 0 || snapshot.CPUPercent > 100 || snapshot.MemoryUsed > snapshot.MemoryTotal {
				t.Fatal("invalid metrics")
			}
			system := invoke("get_system_info", nil).(monitor.SystemInfo)
			if system.Kernel != "Linux" || system.CPUCores == 0 || system.Hostname == "" || system.OperatingSystem == "" {
				t.Fatalf("incomplete system info: %+v", system)
			}
			worker, err := s.sessions.Execute(context.Background(), "monitor", sshclient.MonitorRole, "nohup env FUNSHELL_MONITOR_TEST=value sleep 300 </dev/null >/dev/null 2>&1 & echo $!", true)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.ParseUint(strings.TrimSpace(worker.Stdout), 10, 32)
			if err != nil || pid <= 1 {
				t.Fatal("worker did not start")
			}
			defer s.monitor.Terminate(context.Background(), "monitor", uint32(pid), true)
			processes := invoke("list_processes", nil).([]monitor.Process)
			found := false
			for _, p := range processes {
				if uint64(p.PID) == pid {
					found = p.MemoryBytes > 0 && strings.Contains(p.Command, "sleep")
				}
			}
			if !found {
				t.Fatal("live process absent from list")
			}
			details := invoke("get_process_details", map[string]any{"pid": pid}).(monitor.ProcessDetails)
			if details.Environment["FUNSHELL_MONITOR_TEST"] != "value" || details.Executable == "" || !strings.Contains(details.Command, "sleep") || details.WorkingDirectory == "" {
				t.Fatalf("incomplete process details: %+v", details)
			}
			listeners := invoke("list_socket_listeners", nil).(monitor.ListenerSnapshot)
			found = false
			for _, socket := range listeners.Listeners {
				if socket.Protocol == "tcp" && socket.LocalPort != nil && *socket.LocalPort == 22 {
					found = true
					if socket.AddressFamily != "IPv4" && socket.AddressFamily != "IPv6" {
						t.Fatal("wildcard listener has unknown family")
					}
				}
			}
			if !found {
				t.Fatal("sshd listener absent")
			}
			connections := invoke("list_socket_connections", map[string]any{"protocol": "tcp", "addressFamily": "IPv4", "localPort": 22}).([]monitor.Socket)
			if len(connections) < 3 {
				t.Fatalf("missing authenticated transports: %d", len(connections))
			}
			for _, socket := range connections {
				if socket.LocalPort == nil || *socket.LocalPort != 22 || socket.Protocol != "tcp" {
					t.Fatal("detail filter returned unrelated sockets")
				}
			}
			trace := invoke("trace_route", map[string]any{"target": "127.0.0.1", "remote": true}).(monitor.RouteTrace)
			if !strings.Contains(trace.Output, "127.0.0.1") {
				t.Fatal("loopback trace failed")
			}
			invoke("terminate_process", map[string]any{"pid": pid, "force": false})
			// A canceled interval sample must leave terminal and later monitor RPCs usable.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			raw, _ := json.Marshal(map[string]any{"sessionId": "monitor"})
			if _, err := s.InvokeContext(ctx, "collect_server_snapshot", raw); err == nil {
				t.Fatal("canceled snapshot succeeded")
			}
			if _, err := s.sessions.Latency(context.Background(), "monitor"); err != nil {
				t.Fatalf("monitor transport was closed by sample cancellation: %v", err)
			}
			terminal, err := s.sessions.Execute(context.Background(), "monitor", sshclient.TerminalRole, "id -u", false)
			if err != nil {
				t.Fatal(err)
			}
			if fixture.sudo && strings.TrimSpace(terminal.Stdout) == "0" {
				t.Fatal("terminal identity changed")
			}
		})
	}
}
