package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"funshell/internal/sshclient"
)

type Manager struct {
	mu     sync.Mutex
	closed bool
	active map[string]*activeTunnel
	jobs   sync.WaitGroup
	ssh    *sshclient.Manager
}

type activeTunnel struct {
	profile                           Profile
	sessionID                         string
	ctx                               context.Context
	cancel                            context.CancelFunc
	ready, done                       chan struct{}
	err                               error
	closeErr                          error
	boundPort                         int
	connections, uploaded, downloaded atomic.Uint64
}

func New(ssh *sshclient.Manager) *Manager {
	return &Manager{active: map[string]*activeTunnel{}, ssh: ssh}
}

func (m *Manager) Start(ctx context.Context, p Profile, sessionID string) (Runtime, error) {
	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	if err := p.Validate(); err != nil {
		return Runtime{}, err
	}
	connectionID, err := m.ssh.ConnectionID(sessionID)
	if err != nil {
		return Runtime{}, err
	}
	if connectionID != p.ConnectionID {
		return Runtime{}, errors.New("隧道配置与当前 SSH 连接不匹配")
	}
	f, err := m.ssh.Forwarder(sessionID)
	if err != nil {
		return Runtime{}, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Runtime{}, context.Canceled
	}
	a, exists := m.active[p.ID]
	if exists && a.sessionID != sessionID {
		m.mu.Unlock()
		return Runtime{}, errors.New("隧道已在另一个会话中运行")
	}
	if !exists {
		lifecycle, cancel := context.WithCancel(f.Context)
		a = &activeTunnel{profile: p, sessionID: sessionID, ctx: lifecycle, cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
		m.active[p.ID] = a
		m.jobs.Go(func() { m.run(a, f) })
	}
	m.mu.Unlock()
	// A start request owns only setup; a successful tunnel outlives that RPC.
	var stop func() bool
	if !exists {
		stop = context.AfterFunc(ctx, a.cancel)
		defer stop()
	}
	select {
	case <-ctx.Done():
		return Runtime{}, ctx.Err()
	case <-a.ready:
		if a.err != nil {
			return Runtime{}, a.err
		}
		if err := a.ctx.Err(); err != nil {
			return Runtime{}, err
		}
		return a.runtime(), nil
	}
}

func (a *activeTunnel) runtime() Runtime {
	return Runtime{a.profile.ID, a.sessionID, "running", a.boundPort, a.connections.Load(), a.uploaded.Load(), a.downloaded.Load(), nil}
}

func (m *Manager) run(a *activeTunnel, f *sshclient.Forwarder) {
	defer func() {
		a.cancel()
		m.mu.Lock()
		if m.active[a.profile.ID] == a {
			delete(m.active, a.profile.ID)
		}
		close(a.done)
		m.mu.Unlock()
	}()
	address := net.JoinHostPort(a.profile.BindHost, strconv.Itoa(a.profile.BindPort))
	var listener net.Listener
	if a.profile.Kind == "remote" {
		setup, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		// The listener must use the tunnel lifecycle; the timeout only cancels
		// the whole tunnel when setup stalls and is detached after Listen returns.
		stop := context.AfterFunc(setup, a.cancel)
		listener, a.err = f.Listen(a.ctx, address)
		stop()
		cancel()
	} else {
		listener, a.err = (&net.ListenConfig{}).Listen(a.ctx, "tcp", address)
	}
	if a.err != nil {
		close(a.ready)
		return
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err == nil {
		a.boundPort, err = strconv.Atoi(port)
	}
	if err != nil || a.boundPort < 1 || a.boundPort > 65535 {
		a.err = fmt.Errorf("隧道监听端口无效: %s", listener.Addr())
		listener.Close()
		close(a.ready)
		return
	}
	close(a.ready)
	stop := context.AfterFunc(a.ctx, func() { listener.Close() })
	defer stop()
	var streams sync.WaitGroup
	capacity := make(chan struct{}, 256)
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		if a.ctx.Err() != nil {
			conn.Close()
			break
		}
		select {
		case capacity <- struct{}{}:
			streams.Go(func() { defer func() { <-capacity }(); defer conn.Close(); a.serve(f, conn) })
		default:
			conn.Close()
		}
	}
	a.cancel()
	listener.Close()
	streams.Wait()
	if remote, ok := listener.(*sshclient.ForwardListener); ok {
		if err := remote.WaitClosed(context.Background()); err != nil && f.Context.Err() == nil {
			a.closeErr = fmt.Errorf("取消远端监听失败: %w", err)
		}
	}
}

func (m *Manager) Stop(ctx context.Context, id string) error {
	m.mu.Lock()
	a := m.active[id]
	m.mu.Unlock()
	if a == nil {
		return nil
	}
	a.cancel()
	select {
	case <-a.done:
		return a.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) Statuses() []Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []Runtime{}
	for _, a := range m.active {
		select {
		case <-a.ready:
			if a.err == nil && a.ctx.Err() == nil {
				result = append(result, a.runtime())
			}
		default:
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ProfileID < result[j].ProfileID })
	return result
}

func (m *Manager) CancelAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, a := range m.active {
		a.cancel()
	}
}
func (m *Manager) Close() { m.CancelAll(); m.jobs.Wait() }
