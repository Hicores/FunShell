package geoip

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	geoassets "funshell/src-tauri/assets/geoip"
)

const dataVersion = "ip2region-v3.17.0"

type Info struct {
	IP        string   `json:"ip"`
	Private   bool     `json:"private"`
	Country   *string  `json:"country"`
	Region    *string  `json:"region"`
	City      *string  `json:"city"`
	ISP       *string  `json:"isp"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	CachedAt  string   `json:"cachedAt"`
}
type Service struct {
	directory string
	enabled   func() bool
	once      sync.Once
	err       error
	v4, v6    *searcher
	countries map[string]string
}

func New(config string, enabled func() bool) *Service {
	return &Service{directory: filepath.Join(config, "geoip"), enabled: enabled}
}
func (s *Service) install() {
	if err := os.MkdirAll(s.directory, 0700); err != nil {
		s.err = err
		return
	}
	marker := filepath.Join(s.directory, "version")
	version, _ := os.ReadFile(marker)
	for _, db := range []struct {
		name    string
		size    int64
		version int
	}{{"ip2region_v4.xdb", 11114380, 4}, {"ip2region_v6.xdb", 37258897, 6}} {
		target := filepath.Join(s.directory, db.name)
		info, statErr := os.Stat(target)
		if strings.TrimSpace(string(version)) != dataVersion || statErr != nil || info.Size() != db.size {
			if err := extract(target, db.name+".gz", db.size); err != nil {
				s.err = err
				return
			}
		}
		searcher, err := openSearcher(target, db.version)
		if err != nil {
			s.err = err
			return
		}
		if db.version == 4 {
			s.v4 = searcher
		} else {
			s.v6 = searcher
		}
	}
	if err := os.WriteFile(marker, []byte(dataVersion), 0600); err != nil {
		s.err = err
		return
	}
	data, err := geoassets.Files.ReadFile("countries_zh.json")
	if err != nil {
		s.err = err
		return
	}
	var payload struct {
		Main map[string]struct {
			LocaleDisplayNames struct {
				Territories map[string]string `json:"territories"`
			} `json:"localeDisplayNames"`
		} `json:"main"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		s.err = err
		return
	}
	s.countries = payload.Main["zh-Hans"].LocaleDisplayNames.Territories
	if len(s.countries) == 0 {
		s.err = errors.New("内置中文国家名称数据格式错误")
	}
}
func extract(target, asset string, size int64) (err error) {
	in, err := geoassets.Files.Open(asset)
	if err != nil {
		return err
	}
	defer in.Close()
	reader, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer reader.Close()
	out, err := os.CreateTemp(filepath.Dir(target), ".geoip-*.tmp")
	if err != nil {
		return err
	}
	temporary := out.Name()
	defer func() { out.Close(); os.Remove(temporary) }()
	written, err := io.Copy(out, io.LimitReader(reader, size+1))
	if err != nil {
		return err
	}
	if written != size {
		return errors.New("解压后的数据库大小不正确")
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, target)
}
func local(ip netip.Addr) bool {
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	if ip.Is4() {
		v := ip.As4()
		a, b, c := v[0], v[1], v[2]
		return a == 0 || a >= 224 || a == 100 && b >= 64 && b <= 127 || a == 192 && b == 0 && c == 2 || a == 198 && (b == 18 || b == 19) || a == 198 && b == 51 && c == 100 || a == 203 && b == 0 && c == 113
	}
	return netip.MustParsePrefix("2001:db8::/32").Contains(ip)
}
func field(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" || value == "0" {
		return nil
	}
	return &value
}
func han(value *string) *string {
	if value != nil {
		for _, r := range *value {
			if r >= 0x3400 && r <= 0x9fff {
				return value
			}
		}
	}
	return nil
}
func (s *Service) Lookup(value string) (Info, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return Info{}, errors.New("IP 位置查询目标必须是 IP 地址")
	}
	ip = ip.Unmap()
	r := Info{IP: ip.String(), Private: local(ip), CachedAt: time.Now().UTC().Format(time.RFC3339)}
	if r.Private {
		return r, nil
	}
	if s.enabled != nil && !s.enabled() {
		return r, errors.New("本地 IP 地理信息已在设置中关闭")
	}
	s.once.Do(s.install)
	if s.err != nil {
		return r, s.err
	}
	db := s.v6
	if ip.Is4() {
		db = s.v4
	}
	record, err := db.search(ip)
	if err != nil {
		return r, err
	}
	f := strings.Split(record, "|")
	for len(f) < 5 {
		f = append(f, "")
	}
	r.Country = field(s.countries[f[4]])
	if r.Country == nil {
		r.Country = han(field(f[0]))
		if f[0] == "Reserved" {
			v := "保留地址"
			r.Country = &v
		}
		if f[0] == "Localhost" {
			v := "本地地址"
			r.Country = &v
		}
	}
	r.Region = han(field(f[1]))
	r.City = han(field(f[2]))
	r.ISP = field(f[3])
	return r, nil
}
