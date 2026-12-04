package sshclient

import (
	"context"
	"testing"
	"time"
)

func TestCancelStalledSFTPLeavesSharedTerminalTransportUsable(t *testing.T) {
	for _, stage := range []string{"version", "subsystem"} {
		t.Run(stage, func(t *testing.T) {
			server := startTestSSH(t, func(s *testSSHServer) { s.sftpStall = true; s.subsystemStall = stage == "subsystem" })
			p := server.profile()
			m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
			trustTestHost(t, m, p, server.signer.PublicKey())
			if _, err := m.Connect(context.Background(), p.ID, "sftp", 80, 24); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				channel, err := m.OpenSFTP(ctx, "sftp")
				if channel != nil {
					channel.Close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("stalled SFTP succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("SFTP handshake did not cancel")
			}
			result, err := m.Execute(context.Background(), "sftp", TerminalRole, "test-command", false)
			if err != nil || result.Stdout != "OUT" {
				t.Fatalf("cancel closed the shared SSH transport: %v", err)
			}
		})
	}
}
