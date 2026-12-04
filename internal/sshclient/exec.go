package sshclient

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type Role int

const (
	TerminalRole Role = iota
	MonitorRole
	FileRole
)

type ExecResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitStatus *int   `json:"exitStatus"`
}

type boundedOutput struct {
	mu             sync.Mutex
	stdout, stderr []byte
	overflow       bool
	close          func()
}
type outputWriter struct {
	output *boundedOutput
	stderr bool
}

func (w outputWriter) Write(data []byte) (int, error) {
	o := w.output
	o.mu.Lock()
	if len(o.stdout)+len(o.stderr)+len(data) > 32*1024*1024 {
		o.overflow = true
		o.mu.Unlock()
		o.close()
		return 0, errors.New("SSH 命令输出超过 32 MiB 限制")
	}
	if w.stderr {
		o.stderr = append(o.stderr, data...)
	} else {
		o.stdout = append(o.stdout, data...)
	}
	o.mu.Unlock()
	return len(data), nil
}

func executeTransport(ctx context.Context, t *transport, command string, input []byte) (ExecResult, error) {
	return execute(ctx, t, command, input, true)
}
func execute(ctx context.Context, t *transport, command string, input []byte, abortTransport bool) (ExecResult, error) {
	if err := ctx.Err(); err != nil {
		return ExecResult{}, err
	}
	// OpenChannel/Start can wait for a peer which ignores channel requests. Closing
	// this transport on cancellation unblocks those waits as well as output reads.
	if abortTransport {
		stop := context.AfterFunc(ctx, func() { t.Close() })
		defer stop()
	}
	remote, err := t.client.NewSession()
	if err != nil {
		return ExecResult{}, err
	}
	defer remote.Close()
	stopChannel := context.AfterFunc(ctx, func() { remote.Close() })
	defer stopChannel()
	if err := ctx.Err(); err != nil {
		return ExecResult{}, err
	}
	output := &boundedOutput{close: func() { remote.Close() }}
	remote.Stdout, remote.Stderr = outputWriter{output, false}, outputWriter{output, true}
	if input != nil {
		remote.Stdin = bytes.NewReader(input)
	}
	err = remote.Run(command)
	output.mu.Lock()
	defer output.mu.Unlock()
	result := ExecResult{Stdout: strings.ToValidUTF8(string(output.stdout), "\uFFFD"), Stderr: strings.ToValidUTF8(string(output.stderr), "\uFFFD")}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if output.overflow {
		return result, errors.New("SSH 命令输出超过 32 MiB 限制")
	}
	if err == nil {
		zero := 0
		result.ExitStatus = &zero
		return result, nil
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		status := exit.ExitStatus()
		result.ExitStatus = &status
		return result, nil
	}
	var missing *ssh.ExitMissingError
	if errors.As(err, &missing) {
		return result, nil
	}
	return result, err
}

func (m *Manager) Execute(ctx context.Context, id string, role Role, command string, elevated bool) (ExecResult, error) {
	if role < TerminalRole || role > FileRole {
		return ExecResult{}, errors.New("SSH 通道角色无效")
	}
	s, err := m.get(id)
	if err != nil {
		return ExecResult{}, err
	}
	s.mu.RLock()
	t, sudo, ready := s.roles[role], s.sudo, s.ready
	s.mu.RUnlock()
	if !ready {
		return ExecResult{}, errors.New("终端仍在连接中")
	}
	operation, cancel := context.WithCancel(s.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	var input []byte
	if elevated && sudo != nil {
		command = sudo.command(command)
		input, err = sudo.payload(m.repo.secrets)
		if err != nil {
			return ExecResult{}, err
		}
	}
	select {
	case s.commands <- struct{}{}:
	case <-operation.Done():
		clear(input)
		return ExecResult{}, operation.Err()
	}
	type reply struct {
		result ExecResult
		err    error
	}
	done := make(chan reply, 1)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-s.commands
		clear(input)
		return ExecResult{}, context.Canceled
	}
	m.jobs.Go(func() {
		defer func() { <-s.commands }()
		defer clear(input)
		result, err := execute(operation, t, command, input, false)
		done <- reply{result, err}
	})
	m.mu.Unlock()
	select {
	case <-operation.Done():
		return ExecResult{}, operation.Err()
	case reply := <-done:
		return reply.result, reply.err
	}
}

func (m *Manager) Latency(ctx context.Context, id string) (float64, error) {
	operation, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	started := time.Now()
	result, err := m.Execute(operation, id, MonitorRole, "printf '%s' '__FUNSHELL_LATENCY__'", false)
	if err == nil && result.Stdout != "__FUNSHELL_LATENCY__" {
		err = errors.New("SSH 延迟探针响应不完整")
	}
	return float64(time.Since(started).Microseconds()) / 1000, err
}
