package sshclient

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"funshell/internal/persistence"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

type Descriptor struct {
	ID           string   `json:"id"`
	ConnectionID string   `json:"connectionId"`
	Title        string   `json:"title"`
	State        string   `json:"state"`
	Warnings     []string `json:"warnings,omitempty"`
}
type StatusEvent struct {
	SessionID string  `json:"sessionId"`
	State     string  `json:"state"`
	Message   *string `json:"message"`
}
type OutputEvent struct {
	SessionID  string `json:"sessionId"`
	DataBase64 string `json:"dataBase64"`
}

type Manager struct {
	mu       sync.Mutex
	closed   bool
	sessions map[string]*managedSession
	canceled map[string]time.Time
	jobs     sync.WaitGroup
	repo     repository
	emit     EventSink
}

type managedSession struct {
	id           string
	ctx          context.Context
	cancel       context.CancelFunc
	owned        resources
	stopOnce     sync.Once
	emit         EventSink
	mu           sync.RWMutex
	ready        bool
	profile      Profile
	roles        [3]*transport
	terminal     *ssh.Session
	input        io.WriteCloser
	sudo         *sudoContext
	writeMu      sync.Mutex
	eventMu      sync.Mutex
	active       bool
	ended        bool
	message      *string
	pending      [][]byte
	pendingBytes int
	fileOpening  chan struct{}
	commands     chan struct{}
	forwarding   chan struct{}
}

func NewManager(db *persistence.Database, secrets SecretSource, emit EventSink) *Manager {
	if emit == nil {
		emit = func(string, any) {}
	}
	return &Manager{sessions: map[string]*managedSession{}, canceled: map[string]time.Time{}, repo: repository{db, secrets}, emit: emit}
}

func validSessionID(id string) bool {
	return id != "" && len(id) <= 200 && !strings.ContainsFunc(id, unicode.IsControl)
}

func (m *Manager) reserve(id string) (*managedSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("程序正在关闭")
	}
	if !validSessionID(id) {
		return nil, errors.New("会话标识无效")
	}
	if _, exists := m.sessions[id]; exists {
		return nil, errors.New("会话标识已存在")
	}
	m.pruneCanceled()
	if _, canceled := m.canceled[id]; canceled {
		return nil, context.Canceled
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &managedSession{id: id, ctx: ctx, cancel: cancel, emit: m.emit, fileOpening: make(chan struct{}, 32), commands: make(chan struct{}, 32), forwarding: make(chan struct{}, 32)}
	m.sessions[id] = s
	m.jobs.Add(1)
	context.AfterFunc(ctx, func() { s.finish(nil) })
	return s, nil
}

func (m *Manager) Connect(request context.Context, connectionID, requestedID string, columns, rows int) (_ Descriptor, err error) {
	if err := validateSize(columns, rows); err != nil {
		return Descriptor{}, err
	}
	if requestedID == "" {
		requestedID = uuid.NewString()
	}
	s, err := m.reserve(requestedID)
	if err != nil {
		return Descriptor{}, err
	}
	defer m.jobs.Done()
	stopRequest := context.AfterFunc(request, s.cancel)
	defer stopRequest()
	defer func() {
		if err != nil {
			m.mu.Lock()
			if m.sessions[s.id] == s {
				delete(m.sessions, s.id)
			}
			m.mu.Unlock()
			s.finish(nil)
			message := err.Error()
			m.emit("session-status", StatusEvent{s.id, "error", &message})
		}
	}()
	m.emit("session-status", StatusEvent{s.id, "connecting", nil})
	p, err := m.repo.profile(s.ctx, connectionID)
	if err != nil {
		return Descriptor{}, err
	}
	d := dialer{repo: m.repo}
	candidate, err := d.selectCandidate(s.ctx, p, true)
	if err != nil {
		return Descriptor{}, err
	}
	count := 1
	if p.MultiConnectionMode {
		count = 3
	}
	setup, cancelSetup := context.WithTimeout(s.ctx, connectTimeout(p)*time.Duration(count+1))
	defer cancelSetup()
	stopSetup := context.AfterFunc(setup, func() { s.owned.Close() })
	defer stopSetup()
	first, err := d.authenticated(setup, p, candidate)
	if err != nil {
		return Descriptor{}, err
	}
	if err := s.owned.add(first); err != nil {
		return Descriptor{}, err
	}
	roles := [3]*transport{first, first, first}
	terminal, err := first.client.NewSession()
	if err != nil {
		return Descriptor{}, err
	}
	if err := s.owned.add(terminal); err != nil {
		return Descriptor{}, err
	}
	terminal.Stdout, terminal.Stderr = terminalWriter{s}, terminalWriter{s}
	input, err := terminal.StdinPipe()
	if err != nil {
		return Descriptor{}, err
	}
	if err := terminal.RequestPty("xterm-256color", rows, columns, ssh.TerminalModes{}); err != nil {
		return Descriptor{}, err
	}
	if err := terminal.Shell(); err != nil {
		return Descriptor{}, err
	}
	for i := 1; i < count; i++ {
		roles[i], err = d.authenticated(setup, p, candidate)
		if err != nil {
			return Descriptor{}, err
		}
		if err := s.owned.add(roles[i]); err != nil {
			return Descriptor{}, err
		}
	}
	var sudo *sudoContext
	if p.UseSudo {
		sudo, err = m.repo.prepareSudo(setup, p, roles[2])
		if err != nil {
			return Descriptor{}, err
		}
	}
	if err := setup.Err(); err != nil {
		return Descriptor{}, err
	}
	s.mu.Lock()
	s.profile, s.roles, s.terminal, s.input, s.sudo, s.ready = p, roles, terminal, input, sudo, true
	s.mu.Unlock()
	stopSetup()
	// Only one watcher/keepalive per distinct authenticated transport.
	for i := range count {
		role := roles[i]
		m.jobs.Go(func() { _ = role.client.Wait(); s.finish(nil) })
		m.jobs.Go(func() { s.keepalive(role, time.Duration(max(p.KeepaliveSeconds, 5))*time.Second) })
	}
	m.jobs.Go(func() { _ = terminal.Wait(); s.finish(nil) })
	if p.StartupCommand != nil && *p.StartupCommand != "" {
		if err := s.write([]byte(*p.StartupCommand + "\n")); err != nil && s.ctx.Err() == nil {
			return Descriptor{}, err
		}
	}
	warnings := []string{}
	if p.Compression {
		warnings = append(warnings, "当前 SSH 连接未启用压缩")
	}
	s.eventMu.Lock()
	state := "connected"
	if s.ended {
		state = "disconnected"
	}
	s.eventMu.Unlock()
	return Descriptor{s.id, p.ID, p.Name, state, warnings}, nil
}

func (s *managedSession) finish(message *string) {
	s.stopOnce.Do(func() {
		s.cancel()
		s.owned.Close()
		s.eventMu.Lock()
		defer s.eventMu.Unlock()
		s.ended, s.message = true, message
		if s.active {
			s.emit("session-status", StatusEvent{s.id, "disconnected", message})
		}
	})
}

// Keep short-lived tombstones so closing a tab before its connect RPC arrives
// cannot create a late, invisible connection. Host-key retries are not canceled.
func (m *Manager) pruneCanceled() {
	now := time.Now()
	for id, at := range m.canceled {
		if now.Sub(at) > time.Minute {
			delete(m.canceled, id)
		}
	}
	if len(m.canceled) >= 4096 {
		var oldest string
		var first time.Time
		for id, at := range m.canceled {
			if oldest == "" || at.Before(first) {
				oldest, first = id, at
			}
		}
		delete(m.canceled, oldest)
	}
}

func (m *Manager) Disconnect(id string) error {
	if !validSessionID(id) {
		return errors.New("会话标识无效")
	}
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.pruneCanceled()
	m.canceled[id] = time.Now()
	m.mu.Unlock()
	if s != nil {
		s.finish(nil)
	}
	return nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	sessions := m.sessions
	m.sessions = map[string]*managedSession{}
	m.mu.Unlock()
	for _, s := range sessions {
		s.finish(nil)
	}
	m.jobs.Wait()
}

func (m *Manager) get(id string) (*managedSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || m.closed {
		return nil, errors.New("SSH 会话不存在或已关闭")
	}
	return s, nil
}

func (m *Manager) ConnectionID(id string) (string, error) {
	s, err := m.get(id)
	if err != nil {
		return "", err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.ready {
		return "", errors.New("终端仍在连接中")
	}
	return s.profile.ID, nil
}

type terminalWriter struct{ session *managedSession }

func (w terminalWriter) Write(data []byte) (int, error) {
	s := w.session
	s.eventMu.Lock()
	if s.active {
		s.emit("terminal-output", OutputEvent{s.id, base64.StdEncoding.EncodeToString(data)})
	} else if s.pendingBytes+len(data) <= 4*1024*1024 {
		s.pending = append(s.pending, append([]byte{}, data...))
		s.pendingBytes += len(data)
	} else {
		s.eventMu.Unlock()
		message := "终端输出缓冲区已满"
		s.finish(&message)
		return 0, errors.New(message)
	}
	s.eventMu.Unlock()
	return len(data), nil
}

func (m *Manager) Activate(id string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	if s.active {
		return nil
	}
	for _, data := range s.pending {
		s.emit("terminal-output", OutputEvent{s.id, base64.StdEncoding.EncodeToString(data)})
	}
	s.pending, s.pendingBytes, s.active = nil, 0, true
	if s.ended {
		s.emit("session-status", StatusEvent{s.id, "disconnected", s.message})
	}
	return nil
}

func (s *managedSession) write(data []byte) error {
	s.mu.RLock()
	input, ready := s.input, s.ready
	s.mu.RUnlock()
	if !ready {
		return errors.New("终端仍在连接中")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	for len(data) > 0 {
		n, err := input.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func (m *Manager) Input(id string, data []byte) error {
	if len(data) > 1024*1024 {
		return errors.New("单次终端输入不能超过 1 MiB")
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	return s.write(data)
}

func validateSize(columns, rows int) error {
	if columns < 1 || columns > 4096 || rows < 1 || rows > 4096 {
		return errors.New("终端行列数必须在 1 到 4096 之间")
	}
	return nil
}

func (m *Manager) Resize(id string, columns, rows int) error {
	if err := validateSize(columns, rows); err != nil {
		return err
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.RLock()
	terminal, ready := s.terminal, s.ready
	s.mu.RUnlock()
	if !ready {
		return errors.New("终端仍在连接中")
	}
	return terminal.WindowChange(rows, columns)
}

func (s *managedSession) keepalive(t *transport, interval time.Duration) {
	timer := time.NewTicker(interval)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		result := make(chan error, 1)
		go func() { _, _, err := t.client.SendRequest("keepalive@openssh.com", true, nil); result <- err }()
		deadline := time.NewTimer(3 * interval)
		select {
		case <-s.ctx.Done():
			deadline.Stop()
			<-result
			return
		case err := <-result:
			deadline.Stop()
			if err != nil {
				s.finish(nil)
				return
			}
		case <-deadline.C:
			message := "SSH 保活超时"
			s.finish(&message)
			<-result
			return
		}
	}
}

func (m *Manager) String() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fmt.Sprintf("SSH sessions: %d", len(m.sessions))
}
