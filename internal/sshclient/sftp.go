package sshclient

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// Context binds file work (including local scans) to both its RPC and SSH session.
func (m *Manager) Context(parent context.Context, id string) (context.Context, context.CancelFunc, error) {
	s, err := m.get(id)
	if err != nil {
		return nil, nil, err
	}
	s.mu.RLock()
	ready := s.ready
	s.mu.RUnlock()
	if !ready {
		return nil, nil, errors.New("终端仍在连接中")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(parent, cancel)
	return ctx, func() { stop(); cancel() }, ctx.Err()
}

type SFTP struct {
	Client *sftp.Client
	once   sync.Once
	close  func()
}

func (s *SFTP) Close() error { s.once.Do(s.close); return nil }

// Each operation gets a channel, so canceling a transfer does not close the
// authenticated file transport, another transfer, or a single-mode terminal.
func (m *Manager) OpenSFTP(parent context.Context, id string) (_ *SFTP, err error) {
	ctx, cancel, err := m.Context(parent, id)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return nil, err
	}
	s, err := m.get(id)
	if err != nil {
		cancel()
		return nil, err
	}
	setup, cancelSetup := context.WithTimeout(ctx, 15*time.Second)
	defer cancelSetup()
	select {
	case s.fileOpening <- struct{}{}:
	case <-setup.Done():
		cancel()
		return nil, setup.Err()
	}
	type opened struct {
		handle *SFTP
		err    error
	}
	result := make(chan opened, 1)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-s.fileOpening
		cancel()
		return nil, context.Canceled
	}
	// SSH OpenChannel/RequestSubsystem have no context. Bound outstanding opens
	// and reap late channels without closing the shared authenticated transport.
	// Session shutdown closes that transport and joins these workers as well.
	m.jobs.Go(func() {
		defer func() { <-s.fileOpening }()
		handle, err := openSFTPChannel(ctx, cancel, s, m.repo.secrets)
		result <- opened{handle, err}
	})
	m.mu.Unlock()
	select {
	case <-setup.Done():
		cancel()
		return nil, setup.Err()
	case opened := <-result:
		if opened.err != nil {
			cancel()
		}
		return opened.handle, opened.err
	}
}

func openSFTPChannel(ctx context.Context, cancel context.CancelFunc, s *managedSession, secrets SecretSource) (_ *SFTP, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	t, sudo := s.roles[FileRole], s.sudo
	s.mu.RUnlock()
	remote, err := t.client.NewSession()
	if err != nil {
		return nil, err
	}
	outR, outW := io.Pipe()
	inR, inW := io.Pipe()
	wireOutput, err := remote.StdoutPipe()
	if err != nil {
		remote.Close()
		cancel()
		return nil, err
	}
	wireInput, err := remote.StdinPipe()
	if err != nil {
		remote.Close()
		cancel()
		return nil, err
	}
	remote.Stderr = io.Discard
	handle := &SFTP{}
	handle.close = func() {
		inW.Close()
		inR.Close()
		outR.Close()
		outW.Close()
		remote.Close()
		cancel()
	}
	context.AfterFunc(ctx, func() { handle.Close() })
	defer func() {
		if err != nil {
			handle.Close()
		}
	}()
	if sudo == nil {
		err = remote.RequestSubsystem("sftp")
	} else {
		err = remote.Start(sudo.prefix() + " -- " + shellQuote(sudo.sftpServer))
	}
	if err != nil {
		return nil, err
	}
	go func() { _, copyErr := io.Copy(outW, wireOutput); outW.CloseWithError(copyErr) }()
	go func() { io.Copy(wireInput, inR); wireInput.Close() }()
	if sudo != nil {
		input, revealErr := sudo.payload(secrets)
		if revealErr != nil {
			return nil, revealErr
		}
		if len(input) > 0 {
			_, err = inW.Write(input)
		}
		clear(input)
		if err != nil {
			return nil, err
		}
	}
	handle.Client, err = sftp.NewClientPipe(outR, inW, sftp.MaxPacket(32*1024), sftp.MaxConcurrentRequestsPerFile(32))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return handle, nil
}
