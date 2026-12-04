package sshclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type transport struct {
	client    *ssh.Client
	resources *resources
}

func (t *transport) Close() error { return t.resources.Close() }

type dialer struct{ repo repository }

func address(p Profile) string { return net.JoinHostPort(p.Host, strconv.Itoa(p.Port)) }
func connectTimeout(p Profile) time.Duration {
	return time.Duration(p.ConnectTimeoutSeconds) * time.Second
}

func (d dialer) authenticated(parent context.Context, p Profile, candidate *Candidate) (_ *transport, err error) {
	ctx, cancel := context.WithTimeout(parent, connectTimeout(p))
	defer cancel()
	owned := &resources{}
	stop := context.AfterFunc(ctx, func() { owned.Close() })
	defer stop()
	defer func() {
		if err != nil {
			owned.Close()
		}
	}()
	conn, err := d.candidate(ctx, p, candidate, owned)
	if err != nil {
		return nil, err
	}
	config, cleanup, err := d.repo.clientConfig(ctx, p)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	connection, channels, requests, err := ssh.NewClientConn(conn, address(p), config)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	client := ssh.NewClient(connection, channels, requests)
	if err := owned.add(client); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Deadlines apply only to connecting/authentication, never to an idle terminal.
	_ = conn.SetDeadline(time.Time{})
	return &transport{client: client, resources: owned}, nil
}

func dialTCP(ctx context.Context, endpoint string, owned *resources) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return nil, err
	}
	if err := owned.add(conn); err != nil {
		return nil, err
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	return conn, nil
}

func (d dialer) candidate(ctx context.Context, p Profile, candidate *Candidate, owned *resources) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if candidate == nil || candidate.Kind == "direct" {
		return dialTCP(ctx, address(p), owned)
	}
	switch candidate.Kind {
	case "proxy":
		if candidate.ProxyID == nil {
			return nil, errors.New("代理路线没有指定代理")
		}
		proxy, err := d.repo.proxy(ctx, *candidate.ProxyID)
		if err != nil {
			return nil, err
		}
		return d.proxy(ctx, p, proxy, owned)
	case "jump_host":
		if candidate.JumpConnectionID == nil {
			return nil, errors.New("跳板路线没有指定连接")
		}
		if *candidate.JumpConnectionID == p.ID {
			return nil, errors.New("SSH 跳板连接存在循环引用")
		}
		jump, err := d.repo.profile(ctx, *candidate.JumpConnectionID)
		if err != nil {
			return nil, err
		}
		jumpRoute, err := d.selectCandidate(ctx, jump, false)
		if err != nil {
			return nil, err
		}
		via, err := d.authenticated(ctx, jump, jumpRoute)
		if err != nil {
			return nil, err
		}
		if err := owned.add(via); err != nil {
			return nil, err
		}
		conn, err := via.client.DialContext(ctx, "tcp", address(p))
		if err != nil {
			return nil, err
		}
		if err := owned.add(conn); err != nil {
			return nil, err
		}
		return conn, nil
	default:
		return nil, errors.New("未知的 SSH 路线类型")
	}
}

func (d dialer) selectCandidate(ctx context.Context, p Profile, allowJump bool) (*Candidate, error) {
	if p.RouteID == nil {
		return nil, nil
	}
	route, err := d.repo.route(ctx, *p.RouteID)
	if err != nil {
		return nil, err
	}
	enabled := []Candidate{}
	for _, c := range route.candidates {
		if c.Enabled && (allowJump || c.Kind != "jump_host") {
			enabled = append(enabled, c)
		}
	}
	if len(enabled) == 0 {
		if !allowJump {
			return nil, errors.New("跳板连接自身只能使用直连或代理路线")
		}
		return nil, errors.New("路由没有启用的候选路线")
	}
	if !route.auto {
		for _, c := range enabled {
			if route.fixed != nil && c.ID == *route.fixed {
				return &c, nil
			}
		}
		return nil, errors.New("固定路由候选不存在或不可用")
	}
	type measurement struct {
		candidate Candidate
		elapsed   time.Duration
	}
	measured := []measurement{}
	var hostKeyErr *HostKeyError
	for _, c := range enabled {
		samples := []time.Duration{}
		for range 3 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			started := time.Now()
			err := d.probe(ctx, p, &c)
			if err == nil {
				samples = append(samples, time.Since(started))
			}
			var pending *HostKeyError
			if errors.As(err, &pending) {
				hostKeyErr = pending
				break
			}
		}
		if len(samples) > 0 {
			sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
			measured = append(measured, measurement{c, samples[len(samples)/2]})
		}
	}
	if len(measured) == 0 {
		if hostKeyErr != nil {
			return nil, hostKeyErr
		}
		return nil, errors.New("所有连接路线均不可用")
	}
	sort.SliceStable(measured, func(i, j int) bool { return measured[i].elapsed < measured[j].elapsed })
	return &measured[0].candidate, nil
}

func (d dialer) probe(parent context.Context, p Profile, c *Candidate) error {
	ctx, cancel := context.WithTimeout(parent, connectTimeout(p))
	defer cancel()
	owned := &resources{}
	defer owned.Close()
	stop := context.AfterFunc(ctx, func() { owned.Close() })
	defer stop()
	conn, err := d.candidate(ctx, p, c, owned)
	if err != nil {
		return err
	}
	// Read complete lines: SSH identification often arrives in several TCP reads.
	reader := bufio.NewReader(io.LimitReader(conn, 8192))
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("SSH banner 探测失败: %w", err)
		}
		if strings.HasPrefix(line, "SSH-") {
			return nil
		}
	}
}
