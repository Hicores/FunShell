package sshclient

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
)

// Forwarder keeps tunnels on the terminal transport, including in three-role
// mode. Its context ends with the authenticated session, never with a start RPC.
type Forwarder struct {
	Context   context.Context
	manager   *Manager
	session   *managedSession
	transport *transport
}

func (m *Manager) Forwarder(id string) (*Forwarder, error) {
	s, err := m.get(id)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.ready {
		return nil, errors.New("终端仍在连接中")
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return &Forwarder{s.ctx, m, s, s.roles[TerminalRole]}, nil
}

// SSH channel opens and global forwarding requests have no cancellation API.
// Bound and join the actual workers, and close resources arriving after cancel.
func (f *Forwarder) job(ctx context.Context, work func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case f.session.forwarding <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-f.Context.Done():
		return f.Context.Err()
	}
	f.manager.mu.Lock()
	defer f.manager.mu.Unlock()
	if f.manager.closed || f.Context.Err() != nil {
		<-f.session.forwarding
		return context.Canceled
	}
	f.manager.jobs.Go(func() { defer func() { <-f.session.forwarding }(); work() })
	return nil
}

func (f *Forwarder) Dial(ctx context.Context, address string) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	done := make(chan result)
	if err := f.job(ctx, func() {
		conn, err := f.transport.client.Dial("tcp", address)
		select {
		case done <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				conn.Close()
			}
		case <-f.Context.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}); err != nil {
		return nil, err
	}
	select {
	case r := <-done:
		return r.conn, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.Context.Done():
		return nil, f.Context.Err()
	}
}

type ForwardListener struct {
	net.Listener
	once  sync.Once
	close chan struct{}
	done  chan struct{}
	err   error
}

// Close signals the owned worker. WaitClosed also waits for the server's cancel
// acknowledgement; a stalled peer must not block a stop RPC or close SSH.
func (l *ForwardListener) Close() error { l.once.Do(func() { close(l.close) }); return nil }
func (l *ForwardListener) WaitClosed(ctx context.Context) error {
	select {
	case <-l.done:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *Forwarder) Listen(ctx context.Context, address string) (*ForwardListener, error) {
	type result struct {
		listener *ForwardListener
		err      error
	}
	done := make(chan result)
	if err := f.job(ctx, func() {
		raw, err := f.transport.client.Listen("tcp", address)
		if err != nil {
			select {
			case done <- result{nil, err}:
			case <-ctx.Done():
			case <-f.Context.Done():
			}
			return
		}
		l := &ForwardListener{Listener: raw, close: make(chan struct{}), done: make(chan struct{})}
		select {
		case done <- result{l, nil}:
			select {
			case <-l.close:
			case <-ctx.Done():
			case <-f.Context.Done():
			}
		case <-ctx.Done():
		case <-f.Context.Done():
		}
		l.err = raw.Close()
		close(l.done)
	}); err != nil {
		return nil, err
	}
	select {
	case r := <-done:
		return r.listener, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.Context.Done():
		return nil, f.Context.Err()
	}
}

var _ io.Closer = (*ForwardListener)(nil)
