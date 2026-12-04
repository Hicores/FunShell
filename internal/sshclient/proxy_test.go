package sshclient

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
)

func startTestProxy(t *testing.T, kind, user, password string) (string, int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	sockets := map[net.Conn]bool{}
	var jobs sync.WaitGroup
	acceptDone := make(chan struct{})
	jobs.Go(func() {
		defer close(acceptDone)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			sockets[conn] = true
			mu.Unlock()
			jobs.Go(func() {
				defer conn.Close()
				defer func() { mu.Lock(); delete(sockets, conn); mu.Unlock() }()
				testProxyConnection(conn, kind, user, password)
			})
		}
	})
	t.Cleanup(func() {
		listener.Close()
		<-acceptDone
		mu.Lock()
		for conn := range sockets {
			conn.Close()
		}
		mu.Unlock()
		jobs.Wait()
	})
	endpoint := listener.Addr().(*net.TCPAddr)
	return "127.0.0.1", endpoint.Port
}

func testProxyConnection(conn net.Conn, kind, user, password string) {
	var target string
	reader := bufio.NewReader(conn)
	if kind == "http_connect" {
		request, err := http.ReadRequest(reader)
		if err != nil {
			return
		}
		if user != "" && request.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+password)) {
			io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
			return
		}
		target = request.Host
	} else {
		var greeting [3]byte
		if _, err := io.ReadFull(reader, greeting[:]); err != nil {
			return
		}
		method := byte(0)
		if user != "" {
			method = 2
		}
		if greeting != [3]byte{5, 1, method} {
			return
		}
		conn.Write([]byte{5, method})
		if method == 2 {
			var header [2]byte
			if _, err := io.ReadFull(reader, header[:]); err != nil {
				return
			}
			username := make([]byte, int(header[1]))
			if _, err := io.ReadFull(reader, username); err != nil {
				return
			}
			var size [1]byte
			if _, err := io.ReadFull(reader, size[:]); err != nil {
				return
			}
			secret := make([]byte, int(size[0]))
			if _, err := io.ReadFull(reader, secret); err != nil {
				return
			}
			if string(username) != user || string(secret) != password {
				conn.Write([]byte{1, 1})
				return
			}
			conn.Write([]byte{1, 0})
		}
		var header [4]byte
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return
		}
		length := 0
		switch header[3] {
		case 1:
			length = 4
		case 4:
			length = 16
		case 3:
			var size [1]byte
			if _, err := io.ReadFull(reader, size[:]); err != nil {
				return
			}
			length = int(size[0])
		default:
			return
		}
		host := make([]byte, length)
		if _, err := io.ReadFull(reader, host); err != nil {
			return
		}
		var port [2]byte
		if _, err := io.ReadFull(reader, port[:]); err != nil {
			return
		}
		name := string(host)
		if header[3] != 3 {
			name = net.IP(host).String()
		}
		target = net.JoinHostPort(name, strconv.Itoa(int(binary.BigEndian.Uint16(port[:]))))
	}
	next, err := net.DialTimeout("tcp", target, 2*time.Second)
	if err != nil {
		return
	}
	defer next.Close()
	if kind == "http_connect" {
		io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\nProxy-Agent: test\r\n\r\n")
	} else {
		conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	}
	done := make(chan struct{})
	go func() { io.Copy(next, reader); next.Close(); close(done) }()
	io.Copy(conn, next)
	conn.Close()
	<-done
}

func TestHTTPAndSOCKSProxiesPreserveSSHAndAuthenticate(t *testing.T) {
	for _, kind := range []string{"http_connect", "socks5"} {
		for _, withAuth := range []bool{false, true} {
			t.Run(kind+strconv.FormatBool(withAuth), func(t *testing.T) {
				user, password := "", ""
				if withAuth {
					user, password = "proxy-user", "proxy-password"
				}
				host, port := startTestProxy(t, kind, user, password)
				server := startTestSSH(t, nil)
				p := server.profile()
				routeID := "route"
				p.RouteID = &routeID
				m, db, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password"), "proxy-secret": []byte(password)})
				var username, secret any
				if withAuth {
					username, secret = user, "proxy-secret"
				}
				if err := db.Exec("INSERT INTO proxy_profiles VALUES('proxy','Proxy',?,?,?,?,?)", kind, host, port, username, secret); err != nil {
					t.Fatal(err)
				}
				if err := db.Exec(`INSERT INTO route_profiles VALUES('route','Route',0,'candidate','[{"id":"candidate","kind":"proxy","proxyId":"proxy","enabled":true}]')`); err != nil {
					t.Fatal(err)
				}
				trustTestHost(t, m, p, server.signer.PublicKey())
				if _, err := m.Connect(context.Background(), p.ID, "proxy-session", 80, 24); err != nil {
					t.Fatal(err)
				}
				result, err := m.Execute(context.Background(), "proxy-session", TerminalRole, "test-command", false)
				if err != nil || result.Stdout != "OUT" {
					t.Fatalf("proxied SSH failed: %v", err)
				}
			})
		}
	}
}

func TestJumpHostTrustAndDirectForwarding(t *testing.T) {
	jump := startTestSSH(t, nil)
	target := startTestSSH(t, nil)
	p := target.profile()
	p.ID = "target"
	routeID := "jump-route"
	p.RouteID = &routeID
	m, db, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	jp := jump.profile()
	jp.ID = "jump"
	saveTestProfile(t, db, jp)
	if err := db.Exec(`INSERT INTO route_profiles VALUES('jump-route','Jump',0,'via','[{"id":"via","kind":"jump_host","jumpConnectionId":"jump","enabled":true}]')`); err != nil {
		t.Fatal(err)
	}
	trustTestHost(t, m, p, target.signer.PublicKey())
	_, err := m.Connect(context.Background(), p.ID, "via-jump", 80, 24)
	var pending *HostKeyError
	if !errors.As(err, &pending) || pending.Info.Port != jp.Port {
		t.Fatal("jump host trust was bypassed")
	}
	trustTestHost(t, m, jp, jump.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "via-jump", 80, 24); err != nil {
		t.Fatal(err)
	}
	result, err := m.Execute(context.Background(), "via-jump", TerminalRole, "test-command", false)
	if err != nil || result.Stdout != "OUT" {
		t.Fatalf("jump forwarding failed: %v", err)
	}
	if err := m.Disconnect("via-jump"); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticRoutesFallbackAndJumpCycles(t *testing.T) {
	server := startTestSSH(t, nil)
	p := server.profile()
	routeID := "auto"
	p.RouteID = &routeID
	m, db, _ := managerFixture(t, p, testSecrets{"password": []byte("test-password")})
	if err := db.Exec(`INSERT INTO route_profiles VALUES('auto','Auto',1,NULL,'[{"id":"missing","kind":"proxy","proxyId":"missing","enabled":true},{"id":"direct","kind":"direct","enabled":true}]')`); err != nil {
		t.Fatal(err)
	}
	trustTestHost(t, m, p, server.signer.PublicKey())
	if _, err := m.Connect(context.Background(), p.ID, "auto", 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE route_profiles SET auto_select=0,fixed_candidate_id='self',candidates_json='[{"id":"self","kind":"jump_host","jumpConnectionId":"test","enabled":true}]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Connect(context.Background(), p.ID, "cycle", 80, 24); err == nil {
		t.Fatal("cyclic jump was accepted")
	}
}
