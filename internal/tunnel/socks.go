package tunnel

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"unicode/utf8"
)

func socksReply(w io.Writer, code byte) error {
	_, err := w.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}
func socksTarget(conn io.ReadWriter) (string, error) {
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return "", err
	}
	if greeting[0] != 5 {
		return "", errors.New("仅支持 SOCKS5")
	}
	methods := make([]byte, int(greeting[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return "", err
	}
	if !slices.Contains(methods, byte(0)) {
		conn.Write([]byte{5, 255})
		return "", errors.New("仅支持无认证 SOCKS5")
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	var request [4]byte
	if _, err := io.ReadFull(conn, request[:]); err != nil {
		return "", err
	}
	if request[0] != 5 || request[2] != 0 {
		socksReply(conn, 1)
		return "", errors.New("SOCKS5 请求无效")
	}
	if request[1] != 1 {
		socksReply(conn, 7)
		return "", errors.New("动态隧道仅支持 CONNECT")
	}
	var host string
	switch request[3] {
	case 1, 4:
		length := 4
		if request[3] == 4 {
			length = 16
		}
		address := make([]byte, length)
		if _, err := io.ReadFull(conn, address); err != nil {
			return "", err
		}
		host = net.IP(address).String()
	case 3:
		var length [1]byte
		if _, err := io.ReadFull(conn, length[:]); err != nil {
			return "", err
		}
		address := make([]byte, int(length[0]))
		if _, err := io.ReadFull(conn, address); err != nil {
			return "", err
		}
		host = string(address)
		if !utf8.Valid(address) || !validHost(host) {
			socksReply(conn, 8)
			return "", errors.New("SOCKS5 域名无效")
		}
	default:
		socksReply(conn, 8)
		return "", errors.New("SOCKS5 地址类型无效")
	}
	var port [2]byte
	if _, err := io.ReadFull(conn, port[:]); err != nil {
		return "", err
	}
	value := binary.BigEndian.Uint16(port[:])
	if value == 0 {
		socksReply(conn, 1)
		return "", errors.New("SOCKS5 目标端口无效")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(value))), nil
}
