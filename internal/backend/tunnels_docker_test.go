package backend

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"funshell/internal/persistence"
	"funshell/internal/sshclient"
	"funshell/internal/tunnel"
)

func tunnelEndpoint(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func connectTunnelFixture(t *testing.T, s *Service, port int, multi, sudo bool) (string, string) {
	t.Helper()
	user, password := "root", "FunShellTest!234"
	if sudo {
		user, password = "funshellsudo", "FunShellSudo!234"
	}
	profile := call(t, s, "save_connection", map[string]any{"input": map[string]any{"name": "Tunnel fixture", "host": "127.0.0.1", "port": port, "username": user, "authMethod": "password", "password": password, "useSudo": sudo, "multiConnectionMode": multi, "connectTimeoutSeconds": 5}}).(persistence.Row)
	return profile["id"].(string), "tunnel-session"
}

func startTunnelFixture(t *testing.T, s *Service, connectionID, sessionID string) sshclient.Descriptor {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"connectionId": connectionID, "requestedSessionId": sessionID})
	result, err := s.Invoke("connect_session", raw)
	var host *sshclient.HostKeyError
	if errors.As(err, &host) {
		call(t, s, "trust_host_key", map[string]any{"info": host.Info})
		result, err = s.Invoke("connect_session", raw)
	}
	if err != nil {
		t.Fatal(err)
	}
	return result.(sshclient.Descriptor)
}

func saveTunnelFixture(t *testing.T, s *Service, connectionID, kind string, targetPort int, auto bool) tunnel.Profile {
	t.Helper()
	return call(t, s, "save_tunnel_profile", map[string]any{"profile": map[string]any{"connectionId": connectionID, "name": kind, "kind": kind, "bindHost": "127.0.0.1", "bindPort": 0, "targetHost": "127.0.0.1", "targetPort": targetPort, "autoStart": auto}}).(tunnel.Profile)
}

func readTunnelBanner(t *testing.T, conn net.Conn) {
	t.Helper()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "SSH-2.0-") {
		t.Fatalf("forwarded banner: %q %v", line, err)
	}
	if _, err := conn.Write([]byte("SSH-2.0-FunShellTunnelTest\r\n")); err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Time{})
}

func socksTunnel(t *testing.T, port int, atyp byte, host string, targetPort int) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", tunnelEndpoint(port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	for _, b := range []byte{5, 1, 0} {
		if _, err := conn.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	var method [2]byte
	if _, err := io.ReadFull(conn, method[:]); err != nil || method != [2]byte{5, 0} {
		t.Fatal("SOCKS negotiation failed")
	}
	request := []byte{5, 1, 0, atyp}
	switch atyp {
	case 1:
		request = append(request, net.ParseIP(host).To4()...)
	case 4:
		request = append(request, net.ParseIP(host).To16()...)
	case 3:
		request = append(request, byte(len(host)))
		request = append(request, host...)
	}
	request = binary.BigEndian.AppendUint16(request, uint16(targetPort))
	conn.Write(request)
	var reply [10]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil || reply[0] != 5 || reply[1] != 0 {
		t.Fatalf("SOCKS CONNECT: %v %v", reply, err)
	}
	return conn
}

func TestDockerTunnels(t *testing.T) {
	if os.Getenv("FUNSHELL_DOCKER_SSH") != "1" {
		t.Skip("run scripts/test-go-ssh.ps1")
	}
	for _, fixture := range []struct {
		name        string
		port        int
		multi, sudo bool
	}{{"debian", 2222, true, false}, {"alpine-single", 2223, false, false}, {"rocky", 2224, true, false}, {"sudo", 2222, true, true}} {
		t.Run(fixture.name, func(t *testing.T) {
			s := testService(t)
			connectionID, sessionID := connectTunnelFixture(t, s, fixture.port, fixture.multi, fixture.sudo)
			local := saveTunnelFixture(t, s, connectionID, "local", 22, true)
			descriptor := startTunnelFixture(t, s, connectionID, sessionID)
			if len(descriptor.Warnings) > 0 {
				t.Fatal(descriptor.Warnings)
			}
			statuses := call(t, s, "list_tunnel_statuses", nil).([]tunnel.Runtime)
			if len(statuses) != 1 || statuses[0].ProfileID != local.ID {
				t.Fatal("auto-start did not start local tunnel")
			}
			localState := statuses[0]
			start := func(p tunnel.Profile) tunnel.Runtime {
				return call(t, s, "start_tunnel", map[string]any{"profileId": p.ID, "sessionId": sessionID}).(tunnel.Runtime)
			}
			if again := start(local); again.BoundPort != localState.BoundPort {
				t.Fatal("duplicate start created another listener")
			}
			localConn, err := net.DialTimeout("tcp", tunnelEndpoint(localState.BoundPort), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer localConn.Close()
			readTunnelBanner(t, localConn)
			// Dynamic connections preserve IP/domain forms for resolution remotely.
			dynamic := saveTunnelFixture(t, s, connectionID, "dynamic", 0, false)
			dynamicState := start(dynamic)
			var dynamicConns []net.Conn
			for _, target := range []struct {
				kind byte
				host string
			}{{1, "127.0.0.1"}, {3, "localhost"}, {4, "::1"}} {
				conn := socksTunnel(t, dynamicState.BoundPort, target.kind, target.host, 22)
				readTunnelBanner(t, conn)
				dynamicConns = append(dynamicConns, conn)
			}
			// A failing target must receive a SOCKS failure, never an early success.
			bad, err := net.Dial("tcp", tunnelEndpoint(dynamicState.BoundPort))
			if err != nil {
				t.Fatal(err)
			}
			bad.SetDeadline(time.Now().Add(3 * time.Second))
			bad.Write([]byte{5, 1, 0})
			var method [2]byte
			io.ReadFull(bad, method[:])
			bad.Write([]byte{5, 1, 0, 1, 127, 0, 0, 1, 0, 1})
			var reply [10]byte
			if _, err := io.ReadFull(bad, reply[:]); err != nil || reply[1] == 0 {
				t.Fatalf("unreachable SOCKS target: %v %v", reply, err)
			}
			bad.Close()
			// Reverse forwarding is initiated inside Linux and terminates at a real
			// Windows listener. The response is sent only after a client half-close.
			echo, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer echo.Close()
			var echoJobs sync.WaitGroup
			echoJobs.Go(func() {
				conn, err := echo.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				request, _ := io.ReadAll(conn)
				conn.Write(append([]byte("reply:"), request...))
			})
			_, port, _ := net.SplitHostPort(echo.Addr().String())
			echoPort, _ := strconv.Atoi(port)
			remote := saveTunnelFixture(t, s, connectionID, "remote", echoPort, false)
			remoteState := start(remote)
			f, err := s.sessions.Forwarder(sessionID)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			reverse, err := f.Dial(ctx, tunnelEndpoint(remoteState.BoundPort))
			if err != nil {
				t.Fatal(err)
			}
			stopReverse := context.AfterFunc(ctx, func() { reverse.Close() })
			defer stopReverse()
			reverse.Write([]byte("request"))
			reverse.(interface{ CloseWrite() error }).CloseWrite()
			response, err := io.ReadAll(reverse)
			reverse.Close()
			echoJobs.Wait()
			if err != nil || string(response) != "reply:request" {
				t.Fatalf("reverse half-close lost response: %q %v", response, err)
			}
			for _, state := range s.tunnels.Statuses() {
				if state.Connections == 0 || state.UploadedBytes == 0 || state.DownloadedBytes == 0 {
					t.Fatalf("missing live stats: %+v", state)
				}
				if state.ProfileID == remote.ID && (state.UploadedBytes != 13 || state.DownloadedBytes != 7) {
					t.Fatalf("reverse byte direction changed: %+v", state)
				}
			}
			// Duplicate starts from another session are rejected rather than silently
			// reassigning the profile and closing the original tab's tunnel.
			other := startTunnelFixture(t, s, connectionID, "other-session")
			if len(other.Warnings) != 1 || !strings.Contains(other.Warnings[0], "自动启动隧道") {
				t.Fatal("auto-start conflict did not produce a connection warning")
			}
			raw, _ := json.Marshal(map[string]any{"profileId": local.ID, "sessionId": "other-session"})
			if _, err := s.Invoke("start_tunnel", raw); err == nil {
				t.Fatal("another session hijacked a running tunnel")
			}
			call(t, s, "disconnect_session", map[string]any{"sessionId": "other-session"})
			call(t, s, "stop_tunnel", map[string]any{"profileId": local.ID})
			localConn.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := io.Copy(io.Discard, localConn); err != nil {
				var timeout net.Error
				if errors.As(err, &timeout) && timeout.Timeout() {
					t.Fatal("stopping tunnel kept stream open")
				}
			}
			if conn, err := net.DialTimeout("tcp", tunnelEndpoint(localState.BoundPort), 100*time.Millisecond); err == nil {
				conn.Close()
				t.Fatal("local listener survived stop")
			}
			call(t, s, "stop_tunnel", map[string]any{"profileId": remote.ID})
			if conn, err := f.Dial(ctx, tunnelEndpoint(remoteState.BoundPort)); err == nil {
				conn.Close()
				t.Fatal("remote listener survived stop")
			}
			// Deleting a running profile also closes stalled SOCKS handshakes.
			stalled, err := net.Dial("tcp", tunnelEndpoint(dynamicState.BoundPort))
			if err != nil {
				t.Fatal(err)
			}
			defer stalled.Close()
			stalled.Write([]byte{5})
			call(t, s, "delete_tunnel_profile", map[string]any{"id": dynamic.ID})
			stalled.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := stalled.Read(make([]byte, 1)); err == nil {
				t.Fatal("deleted SOCKS handshake remained open")
			} else {
				var timeout net.Error
				if errors.As(err, &timeout) && timeout.Timeout() {
					t.Fatal("stalled handshake did not cancel")
				}
			}
			if len(s.tunnels.Statuses()) != 0 {
				t.Fatal("stopped tunnel remained in runtime")
			}
			if _, err := s.sessions.Latency(context.Background(), sessionID); err != nil {
				t.Fatal("stopping tunnel closed SSH")
			}
			// Restart and disconnect close every listener/stream through lifecycle.
			restarted := start(local)
			remoteRestarted := start(remote)
			call(t, s, "disconnect_session", map[string]any{"sessionId": sessionID})
			wait, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			for _, id := range []string{local.ID, remote.ID} {
				if err := s.tunnels.Stop(wait, id); err != nil {
					t.Fatal(err)
				}
			}
			if len(s.tunnels.Statuses()) != 0 || remoteRestarted.BoundPort == 0 {
				t.Fatal("session close left tunnel runtime")
			}
			if conn, err := net.DialTimeout("tcp", tunnelEndpoint(restarted.BoundPort), 100*time.Millisecond); err == nil {
				conn.Close()
				t.Fatal("session close left local listener")
			}
			// App shutdown joins both local streams and remote listener cleanup.
			startTunnelFixture(t, s, connectionID, "shutdown-session")
			shutdownLocal := s.tunnels.Statuses()[0]
			call(t, s, "start_tunnel", map[string]any{"profileId": remote.ID, "sessionId": "shutdown-session"})
			if err := s.ServiceShutdown(); err != nil {
				t.Fatal(err)
			}
			if len(s.tunnels.Statuses()) != 0 {
				t.Fatal("shutdown retained tunnels")
			}
			if conn, err := net.DialTimeout("tcp", tunnelEndpoint(shutdownLocal.BoundPort), 100*time.Millisecond); err == nil {
				conn.Close()
				t.Fatal("shutdown retained listener")
			}
		})
	}
}

func TestDockerTunnelFailuresAndProfileEdits(t *testing.T) {
	if os.Getenv("FUNSHELL_DOCKER_SSH") != "1" {
		t.Skip("run scripts/test-go-ssh.ps1")
	}
	s := testService(t)
	connectionID, sessionID := connectTunnelFixture(t, s, 2222, false, false)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	p := saveTunnelFixture(t, s, connectionID, "local", 22, true)
	p.BindPort = occupied.Addr().(*net.TCPAddr).Port
	call(t, s, "save_tunnel_profile", map[string]any{"profile": p})
	descriptor := startTunnelFixture(t, s, connectionID, sessionID)
	if descriptor.State != "connected" || len(descriptor.Warnings) != 1 {
		t.Fatal("failed auto-start hid the usable SSH session")
	}
	occupied.Close()
	args := map[string]any{"profileId": p.ID, "sessionId": sessionID}
	var states [12]tunnel.Runtime
	var jobs sync.WaitGroup
	for i := range states {
		jobs.Go(func() {
			raw, _ := json.Marshal(args)
			result, err := s.Invoke("start_tunnel", raw)
			if err != nil {
				t.Error(err)
				return
			}
			states[i] = result.(tunnel.Runtime)
		})
	}
	jobs.Wait()
	for _, state := range states {
		if state.BoundPort != p.BindPort || state.ProfileID != p.ID {
			t.Fatal("concurrent starts did not share a listener")
		}
	}
	// Editing an active profile stops its old route so the row cannot claim
	// the new destination while still forwarding to the previous target.
	p.Kind = "dynamic"
	p.TargetHost = nil
	p.TargetPort = nil
	call(t, s, "save_tunnel_profile", map[string]any{"profile": p})
	if len(s.tunnels.Statuses()) != 0 {
		t.Fatal("profile edit left the previous route active")
	}
	call(t, s, "start_tunnel", args)
	call(t, s, "delete_tunnel_profile", map[string]any{"id": p.ID})
	remote := saveTunnelFixture(t, s, connectionID, "remote", 22, false)
	remote.BindPort = 22
	call(t, s, "save_tunnel_profile", map[string]any{"profile": remote})
	raw, _ := json.Marshal(map[string]any{"profileId": remote.ID, "sessionId": sessionID})
	if _, err := s.Invoke("start_tunnel", raw); err == nil {
		t.Fatal("remote occupied listener succeeded")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.InvokeContext(ctx, "start_tunnel", raw); err == nil {
		t.Fatal("canceled start succeeded")
	}
	// A profile for a different saved connection cannot use this transport.
	otherID, _ := connectTunnelFixture(t, s, 2222, false, false)
	other := saveTunnelFixture(t, s, otherID, "local", 22, false)
	raw, _ = json.Marshal(map[string]any{"profileId": other.ID, "sessionId": sessionID})
	if _, err := s.Invoke("start_tunnel", raw); err == nil {
		t.Fatal("mismatched saved connection accepted")
	}
	if _, err := s.sessions.Latency(context.Background(), sessionID); err != nil {
		t.Fatal("failed tunnel start broke SSH")
	}
}
