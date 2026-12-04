package monitor

import (
	"context"
	"strings"
	"testing"
)

func TestSnapshotIntervalMemoryRoutesAndProcessUnion(t *testing.T) {
	output := `__UPTIME__
120.4 20
__LOAD__
0.10 0.20 0.30 1/100
__CPU_A__
cpu 100 0 50 850 0 0 0
__CPU_B__
cpu 120 0 60 920 0 0 0
__NET_A__
eth0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0
__NET_B__
eth0: 1200 0 0 0 0 0 0 0 2500 0 0 0 0 0 0 0
new0: 999999 0 0 0 0 0 0 0 999999 0
__ROUTE4__
eth0 00000000 0100000A 0003 0 0 100 00000000 0 0 0
__MEM__
MemTotal: 1000 kB
MemAvailable: 400 kB
SwapTotal: 500 kB
SwapFree: 300 kB
__DF__
Filesystem 1024-blocks Used Available Use% Mounted on
/dev/a 1000 600 400 60% /path with spaces
__PROC__
__TOP_CPU__ 18.4
1 root 100 2.5 init /sbin/init
2 root 400 0.0 memory /opt/memory
1 root 100 2.5 init /sbin/init
`
	r := ParseSnapshot(output)
	if r.UptimeSeconds != 120 || r.CPUPercent != 18.4 || r.MemoryUsed != 600*1024 || r.SwapUsed != 200*1024 || r.Interfaces[0].ReceiveBps != 1000 || r.Interfaces[1].ReceiveBps != 0 {
		t.Fatalf("incorrect snapshot: %+v", r)
	}
	if r.DefaultNetworkInterface == nil || *r.DefaultNetworkInterface != "eth0" || r.Filesystems[0].Total != 1000*1024 || r.Filesystems[0].MountPoint != "/path with spaces" || len(r.TopProcesses) != 2 {
		t.Fatal("route/filesystem/process parsing changed")
	}
	r = ParseSnapshot(strings.ReplaceAll(output, "__TOP_CPU__ 18.4\n", ""))
	if r.CPUPercent != 30 {
		t.Fatal("proc stat fallback incorrect")
	}
}
func TestProcessMetadataAndDetails(t *testing.T) {
	rows := ParseProcessList("__INTERVAL_CPU__\n42 37.5\n__PROCESSES__\n42 root 2048 1.5 sshd /usr/sbin/sshd -D\n")
	if len(rows) != 1 || rows[0].CPUPercent != 37.5 || rows[0].MemoryBytes != 2097152 || rows[0].Command != "/usr/sbin/sshd -D" {
		t.Fatal("process merge incorrect")
	}
	d := ParseProcessDetails("__NAME__\nworker\n__EXE__\n/opt/worker\n__CWD__\n/srv\n__CMD__\nworker arg\n__ENV__\nA=one=two\n", 42)
	if d.Environment["A"] != "one=two" || d.Name != "worker" || d.WorkingDirectory != "/srv" {
		t.Fatal("process details incorrect")
	}
}
func TestSocketFamiliesInterfacesMappedIPsAndCounters(t *testing.T) {
	output := `__ADDRESSES__
2: eth0@if9 inet 10.6.0.5/24 scope global eth0
__SOCKETS4__
tcp LISTEN 0 4096 *:8080 *:* users:(("server",pid=10,fd=3))
__SOCKETS6__
tcp LISTEN 0 4096 *:8080 *:* users:(("server",pid=10,fd=4))
tcp ESTAB 0 0 [::ffff:10.6.0.5]:24000 [::ffff:10.6.4.17]:47178 users:(("vfile",pid=10,fd=4))
__TCPINFO__
ESTAB 0 0 [::ffff:10.6.0.5]:24000 [::ffff:10.6.4.17]:47178
 cubic bytes_sent:246 bytes_received:47104
__SUMMARIES__
tcp	IPv4	10.6.0.5:24000	4200	3180	987654321	123456789
`
	r := ParseListeners(output)
	if len(r.Listeners) != 3 || r.Listeners[0].LocalAddress != "0.0.0.0" || r.Listeners[1].LocalAddress != "::" {
		t.Fatal("wildcard family lost")
	}
	c := r.Listeners[2]
	if c.AddressFamily != "IPv6" || c.LocalAddress != "10.6.0.5" || c.InterfaceName == nil || *c.InterfaceName != "eth0" || c.SentBytes == nil || *c.SentBytes != 246 || c.ReceivedBytes == nil || *c.ReceivedBytes != 47104 {
		t.Fatalf("mapped socket: %+v", c)
	}
	if len(r.Summaries) != 1 || r.Summaries[0].ConnectionCount != 4200 || *r.Summaries[0].ReceivedBps != 123456789 {
		t.Fatal("summary incorrect")
	}
}
func TestRemoteFiltersAndDangerousArguments(t *testing.T) {
	script, err := ConnectionScript("tcp", "IPv4", 22)
	if err != nil || !strings.Contains(script, "ss -H -4tnap state connected '( sport = :22 )'") || !strings.Contains(script, "sed 's/^/tcp /'") {
		t.Fatal("remote source-port filter changed")
	}
	if _, err := ConnectionScript("raw", "IPv4", 22); err == nil {
		t.Fatal("invalid protocol accepted")
	}
	if _, err := ConnectionScript("tcp", "all;id", 22); err == nil {
		t.Fatal("invalid family accepted")
	}
	for _, target := range []string{"x;id", "-help", "x$(id)", "x\ny", ""} {
		if validTarget(target) {
			t.Fatal("unsafe trace target accepted")
		}
	}
	for _, target := range []string{"example.com", "127.0.0.1", "::1"} {
		if !validTarget(target) {
			t.Fatal("valid trace target rejected")
		}
	}
	s := Service{}
	if s.Terminate(context.Background(), "none", 1, false) == nil {
		t.Fatal("PID 1 accepted")
	}
}
