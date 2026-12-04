package tunnel

import (
	"context"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"funshell/internal/sshclient"
)

func (a *activeTunnel) serve(f *sshclient.Forwarder, conn net.Conn) {
	stop := context.AfterFunc(a.ctx, func() { conn.Close() })
	defer stop()
	setup, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	var next net.Conn
	var err error
	if a.profile.Kind == "dynamic" {
		conn.SetDeadline(time.Now().Add(15 * time.Second))
		var address string
		address, err = socksTarget(conn)
		if err != nil {
			return
		}
		next, err = f.Dial(setup, address)
		if err != nil {
			_ = socksReply(conn, 5)
			return
		}
		if err = socksReply(conn, 0); err != nil {
			next.Close()
			return
		}
		conn.SetDeadline(time.Time{})
	} else {
		address := net.JoinHostPort(*a.profile.TargetHost, strconv.Itoa(*a.profile.TargetPort))
		if a.profile.Kind == "remote" {
			next, err = (&net.Dialer{}).DialContext(setup, "tcp", address)
		} else {
			next, err = f.Dial(setup, address)
		}
		if err != nil {
			return
		}
	}
	defer next.Close()
	stopNext := context.AfterFunc(a.ctx, func() { next.Close() })
	defer stopNext()
	a.connections.Add(1)
	// In a reverse tunnel the accepted stream is remote: uploaded still means
	// bytes sent from this Windows client to the SSH server.
	local, remote := conn, next
	if a.profile.Kind == "remote" {
		local, remote = next, conn
	}
	forward(local, remote, &a.uploaded, &a.downloaded)
}

type countedWriter struct {
	io.Writer
	bytes *atomic.Uint64
}

func (w countedWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	w.bytes.Add(uint64(n))
	return n, err
}
func halfClose(conn net.Conn) {
	if c, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = c.CloseWrite()
	}
}
func forward(local, remote net.Conn, uploaded, downloaded *atomic.Uint64) {
	done := make(chan struct{})
	go func() {
		_, err := io.Copy(countedWriter{remote, uploaded}, local)
		halfClose(remote)
		if err != nil {
			local.Close()
			remote.Close()
		}
		close(done)
	}()
	_, err := io.Copy(countedWriter{local, downloaded}, remote)
	halfClose(local)
	if err != nil {
		local.Close()
		remote.Close()
	}
	<-done
}
