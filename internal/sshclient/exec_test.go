package sshclient

import (
	"context"
	"testing"
	"time"
)

func TestCanceledCommandLeavesSharedTransportUsable(t *testing.T) {
	server := startTestSSH(t, nil)
	p := server.profile()
	m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	trustTestHost(t, m, p, server.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "commands", 80, 24); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.Execute(ctx, "commands", MonitorRole, "wait-forever", false); err == nil {
		t.Fatal("blocked command did not cancel")
	}
	result, err := m.Execute(context.Background(), "commands", TerminalRole, "test-command", false)
	if err != nil || result.Stdout != "OUT" {
		t.Fatal("cancel closed shared transport")
	}
}
