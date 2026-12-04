package geoip

import (
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestEmbeddedIPv4IPv6AndConcurrentLookups(t *testing.T) {
	directory := t.TempDir()
	s := New(directory, func() bool { return true })
	for _, test := range []struct{ ip, country, region, city string }{{"1.1.2.1", "中国", "福建省", ""}, {"220.167.110.40", "中国", "", ""}, {"240e:3b7:3273:51d0:cd38:8ae1:e3c0:b708", "中国", "", "深圳市"}, {"8.8.8.8", "美国", "", ""}} {
		info, err := s.Lookup(test.ip)
		if err != nil {
			t.Fatal(err)
		}
		if info.Country == nil || *info.Country != test.country {
			t.Fatalf("country for %s: %+v", test.ip, info)
		}
		if test.region != "" && (info.Region == nil || *info.Region != test.region) {
			t.Fatal("region mismatch")
		}
		if test.city != "" && (info.City == nil || *info.City != test.city) {
			t.Fatal("city mismatch")
		}
	}
	var jobs sync.WaitGroup
	for range 16 {
		jobs.Go(func() {
			if _, err := s.Lookup("8.8.8.8"); err != nil {
				t.Error(err)
			}
		})
	}
	jobs.Wait()
	if len(s.v4.vector)+len(s.v6.vector) != 2*vectorLength {
		t.Fatal("unexpected cache size")
	}
	// A new service reuses the installed version and may run with no write to
	// database files. A truncated database is re-extracted on the next startup.
	if err := os.WriteFile(filepath.Join(directory, "geoip", "ip2region_v4.xdb"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	restored := New(directory, func() bool { return true })
	if _, err := restored.Lookup("1.1.2.1"); err != nil {
		t.Fatal(err)
	}
}
func TestLocalAddressesAndSettingDoNotNeedDatabaseInstallation(t *testing.T) {
	root := t.TempDir()
	enabled := false
	s := New(root, func() bool { return enabled })
	for _, ip := range []string{"10.0.0.1", "203.0.113.2", "100.64.0.1", "::1", "::ffff:192.168.1.1", "2001:db8::8"} {
		info, err := s.Lookup(ip)
		if err != nil || !info.Private {
			t.Fatal("local address not recognized")
		}
	}
	if _, err := s.Lookup("8.8.8.8"); err == nil {
		t.Fatal("disabled lookup succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "geoip")); !os.IsNotExist(err) {
		t.Fatal("disabled lookup installed data")
	}
	if _, err := s.Lookup("example.com"); err == nil {
		t.Fatal("hostname was accepted")
	}
}
func TestCorruptXdbPointersReturnErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "corrupt.xdb")
	data := make([]byte, headerLength+vectorLength+14)
	binary.LittleEndian.PutUint16(data, 3)
	binary.LittleEndian.PutUint16(data[2:], 1)
	binary.LittleEndian.PutUint16(data[16:], 4)
	index := headerLength + (8*256+8)*8
	binary.LittleEndian.PutUint32(data[index:], 0xfffffff0)
	binary.LittleEndian.PutUint32(data[index+4:], 0xfffffff0)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := openSearcher(file, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.search(netip.MustParseAddr("8.8.8.8")); err == nil {
		t.Fatal("invalid index accepted")
	}
}
