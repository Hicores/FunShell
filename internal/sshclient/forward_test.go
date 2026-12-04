package sshclient

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func forwardFixture(t *testing.T, configure func(*testSSHServer)) (*Manager, *Forwarder) {
	t.Helper()
	server := startTestSSH(t, configure)
	p := server.profile()
	p.MultiConnectionMode = true
	m, _, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	trustTestHost(t, m, p, server.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "forward", 80, 24); err != nil {
		t.Fatal(err)
	}
	f, err := m.Forwarder("forward")
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.get("forward")
	if err != nil {
		t.Fatal(err)
	}
	if f.transport != s.roles[TerminalRole] || f.transport == s.roles[MonitorRole] {
		t.Fatal("tunnel did not use the terminal transport")
	}
	return m, f
}

func TestForwardingCancellationReapsLateRemoteListener(t *testing.T) {
	requested, release, canceled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m, f := forwardFixture(t, func(s *testSSHServer) {
		s.globalRequest = func(r *ssh.Request, closed <-chan struct{}) bool {
			switch r.Type {
			case "tcpip-forward":
				close(requested)
				select {
				case <-release:
				case <-closed:
					return true
				}
				r.Reply(true, ssh.Marshal(struct{ Port uint32 }{45001}))
				return true
			case "cancel-tcpip-forward":
				r.Reply(true, nil)
				close(canceled)
				return true
			}
			return false
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := f.Listen(ctx, "127.0.0.1:0"); done <- err }()
	select {
	case <-requested:
	case <-time.After(time.Second):
		t.Fatal("forward request did not arrive")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Listen cancellation blocked")
	}
	if _, err := m.Execute(context.Background(), "forward", TerminalRole, "test-command", false); err != nil {
		t.Fatal("cancel closed the shared transport")
	}
	close(release)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("late remote listener was not canceled")
	}
}

func TestRemoteListenRejectionAndCancelableClose(t *testing.T) {
	closeRequested := make(chan struct{})
	m, f := forwardFixture(t, func(s *testSSHServer) {
		s.globalRequest = func(r *ssh.Request, closed <-chan struct{}) bool {
			switch r.Type {
			case "tcpip-forward":
				var request struct {
					Host string
					Port uint32
				}
				_ = ssh.Unmarshal(r.Payload, &request)
				if request.Port == 1 {
					r.Reply(false, nil)
				} else {
					r.Reply(true, ssh.Marshal(struct{ Port uint32 }{45002}))
				}
				return true
			case "cancel-tcpip-forward":
				close(closeRequested)
				<-closed
				return true
			}
			return false
		}
	})
	if _, err := f.Listen(context.Background(), "127.0.0.1:1"); err == nil {
		t.Fatal("server denial accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, err := f.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	l.Close()
	select {
	case <-closeRequested:
	case <-time.After(time.Second):
		t.Fatal("listener cancellation missing")
	}
	wait, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if !errors.Is(l.WaitClosed(wait), context.DeadlineExceeded) {
		t.Fatal("stalled cancel did not respect deadline")
	}
	// A global request awaiting its reply does not own unrelated SSH channels.
	if _, err := m.Execute(context.Background(), "forward", TerminalRole, "test-command", false); err != nil {
		t.Fatal(err)
	}
	m.Disconnect("forward")
	if f.Context.Err() == nil {
		t.Fatal("forwarder outlived session")
	}
}

func TestStalledDirectForwardOpensAreBoundedAndJoined(t *testing.T) {
	m, f := forwardFixture(t, func(s *testSSHServer) { s.directStall = true })
	for range 40 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		_, err := f.Dial(ctx, "127.0.0.1:22")
		cancel()
		if err == nil {
			t.Fatal("stalled channel succeeded")
		}
	}
	if len(f.session.forwarding) != 32 {
		t.Fatalf("outstanding opens: %d", len(f.session.forwarding))
	}
	done := make(chan struct{})
	go func() { m.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not join channel opens")
	}
	if len(f.session.forwarding) != 0 {
		t.Fatal("unreclaimed forwarding workers")
	}
	if _, err := m.Forwarder("missing"); err == nil {
		t.Fatal("closed session accepted")
	}
}

var _ net.Listener = (*ForwardListener)(nil)
