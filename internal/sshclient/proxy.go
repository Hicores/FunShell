package sshclient

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func (d dialer) proxy(ctx context.Context, target Profile, proxy proxyProfile, owned *resources) (net.Conn, error) {
	conn, err := dialTCP(ctx, net.JoinHostPort(proxy.Host, strconv.Itoa(proxy.Port)), owned)
	if err != nil {
		return nil, err
	}
	var password []byte
	if proxy.SecretID != nil {
		password, err = d.repo.secrets.Reveal(*proxy.SecretID)
		if err != nil {
			return nil, err
		}
		defer clear(password)
	}
	switch proxy.Kind {
	case "http_connect":
		return httpConnect(conn, target, proxy.Username, password)
	case "socks5":
		return socksConnect(conn, target, proxy.Username, password)
	default:
		return nil, errors.New("不支持的代理类型")
	}
}

func httpConnect(conn net.Conn, target Profile, username *string, password []byte) (net.Conn, error) {
	endpoint := address(target)
	auth := ""
	if username != nil && password != nil {
		credentials := append([]byte(*username+":"), password...)
		auth = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString(credentials) + "\r\n"
		clear(credentials)
	}
	if _, err := io.WriteString(conn, "CONNECT "+endpoint+" HTTP/1.1\r\nHost: "+endpoint+"\r\n"+auth+"\r\n"); err != nil {
		return nil, err
	}
	reader := bufio.NewReaderSize(conn, 8192)
	var status int
	consumed := 0
	for lineNo := 0; ; lineNo++ {
		line, err := reader.ReadSlice('\n')
		consumed += len(line)
		if err != nil || consumed > 8192 {
			return nil, errors.New("HTTP CONNECT 代理响应无效或过大")
		}
		if lineNo == 0 {
			parts := strings.Fields(string(line))
			if len(parts) < 2 || (parts[0] != "HTTP/1.1" && parts[0] != "HTTP/1.0") {
				return nil, errors.New("HTTP CONNECT 代理响应无效")
			}
			status, err = strconv.Atoi(parts[1])
			if err != nil || status < 200 || status > 299 {
				return nil, fmt.Errorf("HTTP CONNECT 失败，状态码 %d", status)
			}
		}
		if string(line) == "\r\n" {
			break
		}
	}
	// Preserve a coalesced SSH banner already buffered after the HTTP headers.
	return &bufferedConn{Conn: conn, reader: reader}, nil
}

func socksConnect(conn net.Conn, target Profile, username *string, password []byte) (net.Conn, error) {
	authenticated := username != nil && password != nil
	method := byte(0)
	if authenticated {
		method = 2
	}
	if _, err := conn.Write([]byte{5, 1, method}); err != nil {
		return nil, err
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return nil, err
	}
	if greeting != [2]byte{5, method} {
		return nil, errors.New("SOCKS5 代理不支持所需的认证方式")
	}
	if authenticated {
		if len(*username) == 0 || len(*username) > 255 || len(password) > 255 {
			return nil, errors.New("SOCKS5 用户名或密码长度无效")
		}
		request := append([]byte{1, byte(len(*username))}, []byte(*username)...)
		request = append(request, byte(len(password)))
		request = append(request, password...)
		_, err := conn.Write(request)
		clear(request)
		if err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(conn, greeting[:]); err != nil {
			return nil, err
		}
		if greeting != [2]byte{1, 0} {
			return nil, errors.New("SOCKS5 代理认证失败")
		}
	}
	request := []byte{5, 1, 0}
	if ip := net.ParseIP(target.Host); ip != nil {
		if ipv4 := ip.To4(); ipv4 != nil {
			request = append(request, 1)
			request = append(request, ipv4...)
		} else {
			request = append(request, 4)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(target.Host) == 0 || len(target.Host) > 255 {
			return nil, errors.New("SOCKS5 目标域名长度无效")
		}
		request = append(request, 3, byte(len(target.Host)))
		request = append(request, target.Host...)
	}
	request = binary.BigEndian.AppendUint16(request, uint16(target.Port))
	if _, err := conn.Write(request); err != nil {
		return nil, err
	}
	var response [4]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil {
		return nil, err
	}
	if response[0] != 5 || response[1] != 0 || response[2] != 0 {
		return nil, errors.New("SOCKS5 代理连接目标失败")
	}
	length := 0
	switch response[3] {
	case 1:
		length = 4
	case 4:
		length = 16
	case 3:
		var size [1]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return nil, err
		}
		length = int(size[0])
	default:
		return nil, errors.New("SOCKS5 代理响应地址类型无效")
	}
	if _, err := io.CopyN(io.Discard, conn, int64(length+2)); err != nil {
		return nil, err
	}
	return conn, nil
}
