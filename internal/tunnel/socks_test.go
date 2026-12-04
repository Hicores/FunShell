package tunnel

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
)

type duplex struct {
	io.Reader
	io.Writer
}

func TestSOCKS5TargetsAndRejections(t *testing.T) {
	for _, test := range []struct {
		name    string
		request []byte
		target  string
		code    byte
	}{
		{"ipv4", []byte{5, 1, 0, 1, 127, 0, 0, 1, 0, 80}, "127.0.0.1:80", 0},
		{"domain", append([]byte{5, 1, 0, 3, 11}, append([]byte("example.com"), 0, 80)...), "example.com:80", 0},
		{"ipv6", append([]byte{5, 1, 0, 4}, append(net.ParseIP("::1").To16(), 0, 80)...), "[::1]:80", 0},
		{"udp", []byte{5, 3, 0, 1}, "", 7},
		{"reserved", []byte{5, 1, 1, 1}, "", 1},
		{"type", []byte{5, 1, 0, 9}, "", 8},
		{"zero port", []byte{5, 1, 0, 1, 127, 0, 0, 1, 0, 0}, "", 1},
		{"empty domain", []byte{5, 1, 0, 3, 0, 0, 80}, "", 8},
		{"invalid utf8", []byte{5, 1, 0, 3, 1, 255, 0, 80}, "", 8},
		{"nul domain", []byte{5, 1, 0, 3, 1, 0, 0, 80}, "", 8},
	} {
		t.Run(test.name, func(t *testing.T) {
			var response bytes.Buffer
			input := append([]byte{5, 2, 2, 0}, test.request...)
			target, err := socksTarget(duplex{bytes.NewReader(input), &response})
			if target != test.target || (err != nil) != (test.target == "") {
				t.Fatalf("target=%q err=%v", target, err)
			}
			if !bytes.HasPrefix(response.Bytes(), []byte{5, 0}) {
				t.Fatal("wrong method selection")
			}
			if test.code != 0 && (response.Len() != 12 || response.Bytes()[3] != test.code) {
				t.Fatalf("reply=%v", response.Bytes())
			}
			if test.target != "" && response.Len() != 2 {
				t.Fatal("SOCKS succeeded before connecting the destination")
			}
		})
	}
	var response bytes.Buffer
	if _, err := socksTarget(duplex{bytes.NewReader([]byte{5, 1, 2}), &response}); err == nil || !bytes.Equal(response.Bytes(), []byte{5, 255}) {
		t.Fatal("authentication negotiation accepted")
	}
	for _, input := range [][]byte{{4, 1}, {5}, {5, 1}, {5, 1, 0, 5, 1, 0, 1}, {5, 1, 0, 5, 1, 0, 3, 10, 'a'}} {
		if _, err := socksTarget(duplex{bytes.NewReader(input), io.Discard}); err == nil {
			t.Fatal("truncated request accepted")
		}
	}
}

func TestProfileValidation(t *testing.T) {
	host := "127.0.0.1"
	port := 80
	p := Profile{ID: "p", Name: "Forward", ConnectionID: "c", Kind: "local", BindHost: host, TargetHost: &host, TargetPort: &port}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"", "host\nname", "has space", strings.Repeat("x", 254), "foo/bar"} {
		p.BindHost = host
		if p.Validate() == nil {
			t.Fatal("invalid bind host accepted")
		}
	}
	p.BindHost = "::1"
	p.Kind = "dynamic"
	p.TargetHost = nil
	p.TargetPort = nil
	if p.Validate() != nil {
		t.Fatal("dynamic target incorrectly required")
	}
	p.Kind = "remote"
	if p.Validate() == nil {
		t.Fatal("missing target accepted")
	}
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], 65535)
	var reply bytes.Buffer
	target, err := socksTarget(duplex{bytes.NewReader(append([]byte{5, 1, 0, 5, 1, 0, 1, 127, 0, 0, 1}, encoded[:]...)), &reply})
	if err != nil || target != "127.0.0.1:65535" {
		t.Fatal("port range lost")
	}
}
