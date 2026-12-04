package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"funshell/internal/persistence"
	"golang.org/x/crypto/ssh"
)

type testSecrets map[string][]byte

func (s testSecrets) Reveal(id string) ([]byte, error) {
	value, ok := s[id]
	if !ok {
		return nil, errors.New("missing test secret")
	}
	return append([]byte{}, value...), nil
}

type eventLog struct {
	mu       sync.Mutex
	names    []string
	outputs  []OutputEvent
	statuses []StatusEvent
}

func (l *eventLog) emit(name string, value any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.names = append(l.names, name)
	if event, ok := value.(OutputEvent); ok {
		l.outputs = append(l.outputs, event)
	}
	if event, ok := value.(StatusEvent); ok {
		l.statuses = append(l.statuses, event)
	}
}
func (l *eventLog) output() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var text strings.Builder
	for _, event := range l.outputs {
		data, _ := base64.StdEncoding.DecodeString(event.DataBase64)
		text.Write(data)
	}
	return text.String()
}

func managerFixture(t *testing.T, p Profile, secrets testSecrets) (*Manager, *persistence.Database, *eventLog) {
	t.Helper()
	db, err := persistence.Open(filepath.Join(t.TempDir(), "ssh.db"))
	if err != nil {
		t.Fatal(err)
	}
	log := &eventLog{}
	m := NewManager(db, secrets, log.emit)
	t.Cleanup(func() { m.Close(); db.Close() })
	saveTestProfile(t, db, p)
	return m, db, log
}

func saveTestProfile(t *testing.T, db *persistence.Database, p Profile) {
	t.Helper()
	if err := db.Exec(`INSERT INTO connections(id,name,host,port,username,auth_method,secret_id,key_id,route_id,startup_command,keepalive_seconds,connect_timeout_seconds,compression,multi_connection_mode,use_sudo,sudo_secret_id,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.ID, p.Name, p.Host, p.Port, p.Username, p.AuthMethod, p.SecretID, p.KeyID, p.RouteID, p.StartupCommand, p.KeepaliveSeconds, p.ConnectTimeoutSeconds, p.Compression, p.MultiConnectionMode, p.UseSudo, p.SudoSecretID, persistence.Now(), persistence.Now()); err != nil {
		t.Fatal(err)
	}
}

func trustTestHost(t *testing.T, m *Manager, p Profile, key ssh.PublicKey) {
	t.Helper()
	if err := m.Trust(HostKeyInfo{p.Host, p.Port, key.Type(), ssh.FingerprintSHA256(key)}); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("condition did not become true")
		case <-tick.C:
		}
	}
}

func TestHostTrustTerminalReplayResizeAndExec(t *testing.T) {
	server := startTestSSH(t, nil)
	p := server.profile()
	m, db, events := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	_, err := m.Connect(context.Background(), p.ID, "pending", 100, 30)
	var hostKey *HostKeyError
	if !errors.As(err, &hostKey) || hostKey.Changed {
		t.Fatal("unknown host did not require trust")
	}
	if server.authenticated.Load() != 0 {
		t.Fatal("credentials were sent before host-key confirmation")
	}
	if err := m.Trust(hostKey.Info); err != nil {
		t.Fatal(err)
	}
	descriptor, err := m.Connect(context.Background(), p.ID, "pending", 100, 30)
	if err != nil || descriptor.ID != "pending" || descriptor.State != "connected" {
		t.Fatalf("connect: %v", err)
	}
	if len(events.output()) != 0 {
		t.Fatal("initial output escaped before subscription readiness")
	}
	if err := m.Activate("pending"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return strings.Contains(events.output(), "WELCOME") })
	if err := m.Activate("pending"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(events.output(), "WELCOME") != 1 {
		t.Fatal("output replay duplicated welcome banner")
	}
	if size := <-server.sizes; size != [2]int{100, 30} {
		t.Fatal("initial PTY size incorrect")
	}
	if err := m.Resize("pending", 160, 48); err != nil {
		t.Fatal(err)
	}
	if size := <-server.sizes; size != [2]int{160, 48} {
		t.Fatal("resize request incorrect")
	}
	if err := m.Input("pending", []byte("echo ordered\n")); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return strings.Contains(events.output(), "echo ordered\n") })
	result, err := m.Execute(context.Background(), "pending", TerminalRole, "test-command", false)
	if err != nil || result.Stdout != "OUT" || result.Stderr != "ERR" || result.ExitStatus == nil || *result.ExitStatus != 7 {
		t.Fatalf("exec result/status incorrect: %v", err)
	}
	result, err = m.Execute(context.Background(), "pending", TerminalRole, "missing-status", false)
	if err != nil || result.ExitStatus != nil || result.Stdout != "without status" {
		t.Fatal("missing exit status was not preserved")
	}
	if _, err := m.Latency(context.Background(), "pending"); err != nil {
		t.Fatal(err)
	}
	if err := m.Disconnect("pending"); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE known_hosts SET fingerprint='SHA256:changed'"); err != nil {
		t.Fatal(err)
	}
	_, err = m.Connect(context.Background(), p.ID, "changed", 100, 30)
	if !errors.As(err, &hostKey) || !hostKey.Changed {
		t.Fatal("changed host key was accepted")
	}
}

func TestEncryptedKeyAndKeyboardInteractiveAuthentication(t *testing.T) {
	for _, kind := range []string{"key", "keyboard"} {
		t.Run(kind, func(t *testing.T) {
			_, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			signer, err := ssh.NewSignerFromKey(private)
			if err != nil {
				t.Fatal(err)
			}
			server := startTestSSH(t, func(s *testSSHServer) { s.publicKey = signer.PublicKey(); s.keyboardOnly = kind == "keyboard" })
			p := server.profile()
			secrets := testSecrets{"password": []byte("test-password")}
			if kind == "key" {
				block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("test passphrase"))
				if err != nil {
					t.Fatal(err)
				}
				encoded, _ := json.Marshal(map[string]any{"privateKey": string(pem.EncodeToMemory(block)), "passphrase": "test passphrase"})
				secrets["key-secret"] = encoded
				p.AuthMethod = "public_key"
				id := "key"
				p.KeyID = &id
			}
			m, db, _ := managerFixture(t, p, secrets)
			if kind == "key" {
				if err := db.Exec("INSERT INTO key_profiles VALUES('key','test','ssh-ed25519','test','test','key-secret','now')"); err != nil {
					t.Fatal(err)
				}
			}
			trustTestHost(t, m, p, server.signer.PublicKey())
			if _, err := m.Connect(context.Background(), p.ID, "auth", 80, 24); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSingleAndThreeTransportsHaveIndependentRoles(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "multi"}[multi], func(t *testing.T) {
			server := startTestSSH(t, nil)
			p := server.profile()
			p.MultiConnectionMode = multi
			m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
			trustTestHost(t, m, p, server.signer.PublicKey())
			if _, err := m.Connect(context.Background(), p.ID, "roles", 80, 24); err != nil {
				t.Fatal(err)
			}
			expected := int64(1)
			if multi {
				expected = 3
			}
			if server.authenticated.Load() != expected {
				t.Fatal("wrong authenticated transport count")
			}
			s, err := m.get("roles")
			if err != nil {
				t.Fatal(err)
			}
			if (s.roles[0] == s.roles[1]) == multi || (s.roles[1] == s.roles[2]) == multi {
				t.Fatal("role transport assignment incorrect")
			}
			if err := m.Disconnect("roles"); err != nil {
				t.Fatal(err)
			}
			m.Close()
		})
	}
}

func TestClosingPendingAndPreCanceledConnectionsUnblocksHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	server := startTestSSH(t, nil)
	p := server.profile()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	p.Host = host
	_, _ = host, port
	address := listener.Addr().(*net.TCPAddr)
	p.Port = address.Port
	p.ConnectTimeoutSeconds = 30
	m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	if err := m.Disconnect("early"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Connect(context.Background(), p.ID, "early", 80, 24); !errors.Is(err, context.Canceled) {
		t.Fatal("late connect resurrected canceled tab")
	}
	done := make(chan error, 1)
	go func() { _, err := m.Connect(context.Background(), p.ID, "pending", 80, 24); done <- err }()
	var socket net.Conn
	select {
	case socket = <-accepted:
		defer socket.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("connect did not reach socket")
	}
	if err := m.Disconnect("pending"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled handshake succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect did not cancel handshake")
	}
}

func TestDisconnectAndShutdownCancelCommandAndTransportWaits(t *testing.T) {
	server := startTestSSH(t, nil)
	p := server.profile()
	m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	trustTestHost(t, m, p, server.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "exec", 80, 24); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.Execute(context.Background(), "exec", MonitorRole, "wait-forever", false)
		done <- err
	}()
	select {
	case <-server.commands:
	case <-time.After(2 * time.Second):
		t.Fatal("exec did not start")
	}
	m.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled command succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown left exec blocked")
	}
}

func TestSudoUsesSecretStdinAndSeparateFileTransport(t *testing.T) {
	server := startTestSSH(t, func(s *testSSHServer) { s.sudoPassword = "sudo test password" })
	p := server.profile()
	p.MultiConnectionMode = true
	p.UseSudo = true
	secret := "sudo"
	p.SudoSecretID = &secret
	m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password"), "sudo": []byte("sudo test password")})
	trustTestHost(t, m, p, server.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "sudo", 80, 24); err != nil {
		t.Fatal(err)
	}
	result, err := m.Execute(context.Background(), "sudo", FileRole, "id -u", true)
	if err != nil || strings.TrimSpace(result.Stdout) != "0" {
		t.Fatalf("sudo execution failed: %v", err)
	}
	for len(server.commands) > 0 {
		if command := <-server.commands; strings.Contains(command, "sudo test password") {
			t.Fatal("password leaked into command")
		}
	}
}
