package sshclient

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

type testSSHServer struct {
	listener       net.Listener
	signer         ssh.Signer
	authenticated  atomic.Int64
	mu             sync.Mutex
	sockets        map[net.Conn]bool
	jobs           sync.WaitGroup
	publicKey      ssh.PublicKey
	sudoPassword   string
	keyboardOnly   bool
	sftpStall      bool
	subsystemStall bool
	globalRequest  func(*ssh.Request, <-chan struct{}) bool
	directStall    bool
	sizes          chan [2]int
	commands       chan string
}

func startTestSSH(t *testing.T, configure func(*testSSHServer)) *testSSHServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSHServer{listener: listener, signer: signer, sockets: map[net.Conn]bool{}, sizes: make(chan [2]int, 32), commands: make(chan string, 64)}
	if configure != nil {
		configure(s)
	}
	acceptDone := make(chan struct{})
	s.jobs.Go(func() {
		defer close(acceptDone)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.sockets[conn] = true
			s.mu.Unlock()
			s.jobs.Go(func() { s.serve(conn) })
		}
	})
	t.Cleanup(func() { listener.Close(); <-acceptDone; s.dropConnections(); s.jobs.Wait() })
	return s
}

func (s *testSSHServer) dropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.sockets {
		conn.Close()
	}
}

func (s *testSSHServer) profile() Profile {
	host, port, _ := net.SplitHostPort(s.listener.Addr().String())
	number, _ := strconv.Atoi(port)
	secret := "password"
	return Profile{ID: "test", Name: "Test", Host: host, Port: number, Username: "test", AuthMethod: "password", SecretID: &secret, KeepaliveSeconds: 30, ConnectTimeoutSeconds: 2}
}

func (s *testSSHServer) serve(socket net.Conn) {
	defer func() { socket.Close(); s.mu.Lock(); delete(s.sockets, socket); s.mu.Unlock() }()
	config := &ssh.ServerConfig{}
	if !s.keyboardOnly {
		config.PasswordCallback = func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if bytes.Equal(password, []byte("test-password")) {
				return nil, nil
			}
			return nil, io.EOF
		}
	}
	config.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		answers, err := challenge("test", "", []string{"Password:"}, []bool{false})
		if err != nil || len(answers) != 1 || answers[0] != "test-password" {
			return nil, io.EOF
		}
		return nil, nil
	}
	config.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if s.publicKey != nil && bytes.Equal(key.Marshal(), s.publicKey.Marshal()) {
			return nil, nil
		}
		return nil, io.EOF
	}
	config.AddHostKey(s.signer)
	connection, channels, requests, err := ssh.NewServerConn(socket, config)
	if err != nil {
		return
	}
	s.authenticated.Add(1)
	closed := make(chan struct{})
	s.jobs.Go(func() { connection.Wait(); close(closed) })
	s.jobs.Go(func() {
		for request := range requests {
			if s.globalRequest != nil && s.globalRequest(request, closed) {
				continue
			}
			if request.WantReply {
				request.Reply(true, nil)
			}
		}
	})
	for channel := range channels {
		switch channel.ChannelType() {
		case "session":
			remote, requests, err := channel.Accept()
			if err != nil {
				continue
			}
			s.jobs.Go(func() { s.session(remote, requests, closed) })
		case "direct-tcpip":
			if s.directStall {
				s.jobs.Go(func() { <-closed; channel.Reject(ssh.ConnectionFailed, "closed") })
				continue
			}
			var target struct {
				Host       string
				Port       uint32
				Origin     string
				OriginPort uint32
			}
			if ssh.Unmarshal(channel.ExtraData(), &target) != nil {
				channel.Reject(ssh.ConnectionFailed, "invalid target")
				continue
			}
			next, err := net.Dial("tcp", net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))))
			if err != nil {
				channel.Reject(ssh.ConnectionFailed, "unreachable")
				continue
			}
			remote, requests, err := channel.Accept()
			if err != nil {
				next.Close()
				continue
			}
			s.jobs.Go(func() { ssh.DiscardRequests(requests) })
			s.jobs.Go(func() {
				defer remote.Close()
				defer next.Close()
				done := make(chan struct{})
				go func() { io.Copy(next, remote); next.Close(); close(done) }()
				io.Copy(remote, next)
				remote.Close()
				<-done
			})
		default:
			channel.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (s *testSSHServer) session(channel ssh.Channel, requests <-chan *ssh.Request, closed <-chan struct{}) {
	defer channel.Close()
	for request := range requests {
		switch request.Type {
		case "subsystem":
			if s.subsystemStall {
				<-closed
				return
			}
			request.Reply(true, nil)
			if s.sftpStall {
				io.Copy(io.Discard, channel)
				return
			}
		case "pty-req":
			var dimensions struct {
				Term                         string
				Columns, Rows, Width, Height uint32
				Modes                        string
			}
			if ssh.Unmarshal(request.Payload, &dimensions) != nil {
				request.Reply(false, nil)
				continue
			}
			s.sizes <- [2]int{int(dimensions.Columns), int(dimensions.Rows)}
			request.Reply(true, nil)
		case "window-change":
			var dimensions struct{ Columns, Rows, Width, Height uint32 }
			if ssh.Unmarshal(request.Payload, &dimensions) == nil {
				s.sizes <- [2]int{int(dimensions.Columns), int(dimensions.Rows)}
			}
		case "shell":
			request.Reply(true, nil)
			channel.Write([]byte("WELCOME\r\n"))
			s.jobs.Go(func() { io.Copy(channel, channel) })
		case "exec":
			var payload struct{ Command string }
			if ssh.Unmarshal(request.Payload, &payload) != nil {
				request.Reply(false, nil)
				continue
			}
			request.Reply(true, nil)
			s.commands <- payload.Command
			if payload.Command == "wait-forever" {
				<-closed
				return
			}
			if payload.Command == "missing-status" {
				channel.Write([]byte("without status"))
				channel.CloseWrite()
				return
			}
			status := uint32(0)
			var stdout, stderr string
			switch {
			case payload.Command == "printf '%s' '__FUNSHELL_LATENCY__'":
				stdout = "__FUNSHELL_LATENCY__"
			case payload.Command == "test-command":
				stdout, stderr, status = "OUT", "ERR", 7
			case payload.Command == "id -u":
				stdout = "0\n"
				if s.sudoPassword != "" {
					stdout = "1000\n"
				}
			case strings.HasPrefix(payload.Command, "sudo -n") && s.sudoPassword != "":
				stderr, status = "sudo: a password is required", 1
			case strings.HasPrefix(payload.Command, "sudo -S"):
				input, _ := io.ReadAll(channel)
				if string(input) != s.sudoPassword+"\n" {
					stderr, status = "sudo: incorrect password", 1
				} else if strings.Contains(payload.Command, "__FUNSHELL_SFTP_SERVER_MISSING__") {
					stdout = "/usr/lib/openssh/sftp-server\n"
				} else if strings.Contains(payload.Command, sudoSuccess) {
					stdout = sudoSuccess + "\n"
				} else {
					stdout = "0\n"
				}
			default:
				stdout = payload.Command
			}
			channel.Write([]byte(stdout))
			channel.Stderr().Write([]byte(stderr))
			channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
			channel.CloseWrite()
			return
		default:
			request.Reply(false, nil)
		}
	}
}
