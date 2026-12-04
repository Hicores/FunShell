package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func requireDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("FUNSHELL_DOCKER_SSH") != "1" {
		t.Skip("run scripts/test-go-ssh.ps1 for isolated Debian/Alpine/Rocky SSH fixtures")
	}
}

func dockerConnect(t *testing.T, m *Manager, p Profile, id string) {
	t.Helper()
	_, err := m.Connect(context.Background(), p.ID, id, 100, 30)
	var pending *HostKeyError
	if errors.As(err, &pending) {
		if err := m.Trust(pending.Info); err != nil {
			t.Fatal(err)
		}
		_, err = m.Connect(context.Background(), p.ID, id, 100, 30)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestDockerSSH(t *testing.T) {
	requireDocker(t)
	for _, fixture := range []struct {
		name string
		port int
	}{{"debian", 2222}, {"alpine", 2223}, {"rocky", 2224}} {
		t.Run(fixture.name, func(t *testing.T) {
			password := "docker-password"
			p := Profile{ID: fixture.name, Name: fixture.name, Host: "127.0.0.1", Port: fixture.port, Username: "root", AuthMethod: "password", SecretID: &password, KeepaliveSeconds: 30, ConnectTimeoutSeconds: 5, MultiConnectionMode: true}
			m, _, events := managerFixture(t, p, testSecrets{password: []byte("FunShellTest!234")})
			dockerConnect(t, m, p, "docker")
			if err := m.Activate("docker"); err != nil {
				t.Fatal(err)
			}
			if err := m.Resize("docker", 132, 44); err != nil {
				t.Fatal(err)
			}
			if err := m.Input("docker", []byte("printf '__GO_TERMINAL_READY__\\n'; stty size\n")); err != nil {
				t.Fatal(err)
			}
			eventually(t, func() bool { return strings.Contains(events.output(), "44 132") })
			for _, role := range []Role{TerminalRole, MonitorRole, FileRole} {
				result, err := m.Execute(context.Background(), "docker", role, "printf '__GO_EXEC_READY__'; printf '__GO_ERR__' >&2; exit 7", false)
				if err != nil || result.Stdout != "__GO_EXEC_READY__" || result.Stderr != "__GO_ERR__" || result.ExitStatus == nil || *result.ExitStatus != 7 {
					t.Fatalf("role %d exec failed: %v", role, err)
				}
			}
			if _, err := m.Latency(context.Background(), "docker"); err != nil {
				t.Fatal(err)
			}
			if err := m.Disconnect("docker"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDockerPublicKeyAuthentication(t *testing.T) {
	requireDocker(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	compose, err := filepath.Abs("../../tests/fixtures/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	project := os.Getenv("FUNSHELL_DOCKER_PROJECT")
	if project == "" {
		t.Fatal("missing isolated Docker project")
	}
	command := exec.Command("docker", "compose", "-p", project, "-f", compose, "exec", "-T", "debian", "sh", "-c", "cat >> /root/.ssh/authorized_keys")
	command.Stdin = strings.NewReader(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("authorize generated test key: %v: %s", err, output)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte("fixture passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(map[string]any{"privateKey": string(pem.EncodeToMemory(block)), "passphrase": "fixture passphrase"})
	keyID := "docker-key"
	p := Profile{ID: "key", Name: "Key", Host: "127.0.0.1", Port: 2222, Username: "root", AuthMethod: "public_key", KeyID: &keyID, KeepaliveSeconds: 30, ConnectTimeoutSeconds: 5}
	m, db, _ := managerFixture(t, p, testSecrets{"key-secret": encoded})
	if err := db.Exec("INSERT INTO key_profiles VALUES('docker-key','Test','ssh-ed25519','test','test','key-secret','now')"); err != nil {
		t.Fatal(err)
	}
	dockerConnect(t, m, p, "docker-key")
	result, err := m.Execute(context.Background(), "docker-key", TerminalRole, "id -u", false)
	if err != nil || strings.TrimSpace(result.Stdout) != "0" {
		t.Fatalf("public key login failed: %v", err)
	}
}

func TestDockerSudo(t *testing.T) {
	requireDocker(t)
	for _, fixture := range []struct {
		user    string
		wrong   bool
		allowed bool
	}{{"funshellsudo", false, true}, {"funshellnopass", false, true}, {"funshellsudo", true, false}, {"funshellnosudo", false, false}} {
		t.Run(fixture.user+map[bool]string{true: "-wrong-password", false: ""}[fixture.wrong], func(t *testing.T) {
			password, sudoID := "ssh-secret", "sudo-secret"
			sudoPassword := "FunShellSudo!234"
			if fixture.wrong {
				sudoPassword = "incorrect test sudo password"
			}
			p := Profile{ID: "sudo", Name: "Sudo", Host: "127.0.0.1", Port: 2222, Username: fixture.user, AuthMethod: "password", SecretID: &password, SudoSecretID: &sudoID, UseSudo: true, MultiConnectionMode: true, KeepaliveSeconds: 30, ConnectTimeoutSeconds: 5}
			m, _, _ := managerFixture(t, p, testSecrets{password: []byte("FunShellSudo!234"), sudoID: []byte(sudoPassword)})
			_, err := m.Connect(context.Background(), p.ID, "sudo", 100, 30)
			var pending *HostKeyError
			if errors.As(err, &pending) {
				if err := m.Trust(pending.Info); err != nil {
					t.Fatal(err)
				}
				_, err = m.Connect(context.Background(), p.ID, "sudo", 100, 30)
			}
			if !fixture.allowed {
				if err == nil {
					t.Fatal("invalid sudo configuration connected")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, role := range []Role{MonitorRole, FileRole} {
				result, err := m.Execute(context.Background(), "sudo", role, "id -u", true)
				if err != nil || strings.TrimSpace(result.Stdout) != "0" {
					t.Fatalf("elevated role %d failed: %v", role, err)
				}
			}
			result, err := m.Execute(context.Background(), "sudo", TerminalRole, "id -u", false)
			if err != nil || strings.TrimSpace(result.Stdout) == "0" {
				t.Fatal("terminal identity changed")
			}
		})
	}
}
