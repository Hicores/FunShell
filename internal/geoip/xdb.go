package geoip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"os"
	"unicode/utf8"
)

const headerLength = 256
const vectorLength = 256 * 256 * 8

type searcher struct {
	path    string
	version int
	size    int64
	vector  []byte
}

func openSearcher(path string, version int) (*searcher, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	header := make([]byte, headerLength)
	if _, err := io.ReadFull(f, header); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint16(header) != 3 || binary.LittleEndian.Uint16(header[2:]) != 1 || int(binary.LittleEndian.Uint16(header[16:])) != version {
		return nil, errors.New("不支持的 XDB 数据库格式")
	}
	vector := make([]byte, vectorLength)
	if _, err := io.ReadFull(f, vector); err != nil {
		return nil, err
	}
	return &searcher{path, version, info.Size(), vector}, nil
}
func (s *searcher) search(ip netip.Addr) (string, error) {
	if (s.version == 4) != ip.Is4() {
		return "", errors.New("IP 版本与 XDB 数据库不匹配")
	}
	address := ip.AsSlice()
	vectorOffset := (int(address[0])*256 + int(address[1])) * 8
	start, end := int64(binary.LittleEndian.Uint32(s.vector[vectorOffset:])), int64(binary.LittleEndian.Uint32(s.vector[vectorOffset+4:]))
	if start == 0 || end == 0 {
		return "", nil
	}
	length := len(address)*2 + 6
	if start < headerLength+vectorLength || end < start || end+int64(length) > s.size || (end-start)%int64(length) != 0 {
		return "", errors.New("XDB 索引指针超出数据库范围")
	}
	f, err := os.Open(s.path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	segment := make([]byte, length)
	for left, right := int64(0), (end-start)/int64(length); left <= right; {
		middle := (left + right) / 2
		if _, err := f.ReadAt(segment, start+middle*int64(length)); err != nil {
			return "", err
		}
		var below, above bool
		if s.version == 4 {
			value := binary.BigEndian.Uint32(address)
			below = value < binary.LittleEndian.Uint32(segment)
			above = value > binary.LittleEndian.Uint32(segment[4:])
		} else {
			below = bytes.Compare(address, segment[:16]) < 0
			above = bytes.Compare(address, segment[16:32]) > 0
		}
		if below {
			right = middle - 1
			continue
		}
		if above {
			left = middle + 1
			continue
		}
		data := segment[len(address)*2:]
		size := int64(binary.LittleEndian.Uint16(data))
		offset := int64(binary.LittleEndian.Uint32(data[2:]))
		if offset < headerLength+vectorLength || offset+size > s.size {
			return "", errors.New("XDB 数据指针超出数据库范围")
		}
		value := make([]byte, int(size))
		if _, err := f.ReadAt(value, offset); err != nil {
			return "", err
		}
		if !utf8.Valid(value) {
			return "", errors.New("XDB 记录不是有效 UTF-8")
		}
		return string(value), nil
	}
	return "", nil
}
