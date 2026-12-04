package tunnel

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestForwardHalfCloseRetainsResponseAndCountsLiveBytes(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	var uploaded, downloaded atomic.Uint64
	done := make(chan struct{})
	go func() {
		defer close(done)
		local, err := proxy.Accept()
		if err != nil {
			return
		}
		defer local.Close()
		remote, err := net.Dial("tcp", target.Addr().String())
		if err != nil {
			return
		}
		defer remote.Close()
		forward(local, remote, &uploaded, &downloaded)
	}()
	requestSeen := make(chan struct{})
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		prefix := make([]byte, 7)
		if _, err := io.ReadFull(conn, prefix); err != nil {
			return
		}
		close(requestSeen)
		remaining, err := io.ReadAll(conn)
		if err != nil {
			return
		}
		conn.Write(append([]byte("response:"), append(prefix, remaining...)...))
	}()
	conn, err := net.Dial("tcp", proxy.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	conn.Write([]byte("request"))
	select {
	case <-requestSeen:
	case <-time.After(time.Second):
		t.Fatal("payload not forwarded")
	}
	deadline := time.Now().Add(time.Second)
	for uploaded.Load() != 7 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if uploaded.Load() != 7 {
		t.Fatal("upload counter did not update while stream was open")
	}
	conn.Write([]byte(" after prefix"))
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(conn)
	if err != nil || string(response) != "response:request after prefix" {
		t.Fatalf("half-close lost reply: %q %v", response, err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("half-closed streams did not finish")
	}
	if uploaded.Load() != 20 || downloaded.Load() != 29 {
		t.Fatalf("counts: %d / %d", uploaded.Load(), downloaded.Load())
	}
}
