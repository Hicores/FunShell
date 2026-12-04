package monitor

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

func endpoint(value string) (string, *uint16) {
	i := strings.LastIndex(value, ":")
	if i < 0 {
		return value, nil
	}
	address := strings.Trim(value[:i], "[]")
	port, err := strconv.ParseUint(value[i+1:], 10, 16)
	if err != nil {
		return address, nil
	}
	p := uint16(port)
	return address, &p
}
func normalized(address, family string) string {
	if address == "*" {
		if family == "IPv4" {
			return "0.0.0.0"
		}
		if family == "IPv6" {
			return "::"
		}
	}
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is4In6() {
		return ip.Unmap().String()
	}
	return address
}
func familyOf(local, remote string) string {
	value := local
	if value == "" || value == "*" {
		value = remote
	}
	if strings.Contains(value, ":") {
		return "IPv6"
	}
	if strings.Contains(value, ".") {
		return "IPv4"
	}
	return "未知"
}
func metric(line, label string) *uint64 {
	_, value, ok := strings.Cut(line, label)
	if !ok {
		return nil
	}
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	v, err := strconv.ParseUint(value[:end], 10, 64)
	if err != nil {
		return nil
	}
	return &v
}
func socketKey(local string, lp *uint16, remote string, rp *uint16, family string) string {
	port := func(v *uint16) string {
		if v == nil {
			return "*"
		}
		return strconv.Itoa(int(*v))
	}
	return family + "|" + local + "|" + port(lp) + "|" + remote + "|" + port(rp)
}
func ParseSockets(output string) []Socket {
	s := sections(output)
	interfaces := map[string]string{}
	for _, line := range s["ADDRESSES"] {
		f := strings.Fields(line)
		if len(f) < 4 || (f[2] != "inet" && f[2] != "inet6") {
			continue
		}
		address := strings.Split(strings.Split(f[3], "/")[0], "%")[0]
		interfaces[address] = strings.Split(f[1], "@")[0]
	}
	result := []Socket{}
	for _, section := range []struct{ name, family string }{{"SOCKETS", ""}, {"SOCKETS4", "IPv4"}, {"SOCKETS6", "IPv6"}} {
		for _, line := range s[section.name] {
			f := strings.Fields(line)
			if len(f) < 6 || (f[0] != "tcp" && f[0] != "udp") {
				continue
			}
			local, lp := endpoint(f[4])
			remote, rp := endpoint(f[5])
			family := section.family
			if family == "" {
				family = familyOf(local, remote)
			}
			local, remote = normalized(local, family), normalized(remote, family)
			r := Socket{Protocol: f[0], AddressFamily: family, State: f[1], LocalAddress: local, LocalPort: lp, RemoteAddress: remote, RemotePort: rp}
			if local != "0.0.0.0" && local != "::" && local != "*" {
				address, zone, hasZone := strings.Cut(local, "%")
				name := interfaces[address]
				if hasZone {
					name = zone
				}
				if name == "" && (address == "127.0.0.1" || address == "::1") {
					name = "lo"
				}
				if name != "" {
					r.InterfaceName = &name
				}
			}
			process := strings.Join(f[6:], " ")
			if pid := metric(process, "pid="); pid != nil && *pid <= 0xffffffff {
				value := uint32(*pid)
				r.PID = &value
			}
			if _, rest, ok := strings.Cut(process, "((\""); ok {
				name, _, _ := strings.Cut(rest, "\"")
				r.Process = &name
			}
			result = append(result, r)
		}
	}
	keys := map[string][]int{}
	for i, r := range result {
		key := socketKey(r.LocalAddress, r.LocalPort, r.RemoteAddress, r.RemotePort, r.AddressFamily)
		keys[key] = append(keys[key], i)
	}
	key := ""
	for _, line := range s["TCPINFO"] {
		f := strings.Fields(line)
		if len(f) >= 5 {
			_, queue1 := strconv.ParseUint(f[1], 10, 64)
			_, queue2 := strconv.ParseUint(f[2], 10, 64)
			if queue1 == nil && queue2 == nil {
				local, lp := endpoint(f[3])
				remote, rp := endpoint(f[4])
				family := familyOf(local, remote)
				key = socketKey(normalized(local, family), lp, normalized(remote, family), rp, family)
				continue
			}
		}
		if key == "" {
			continue
		}
		sent, received := metric(line, "bytes_sent:"), metric(line, "bytes_received:")
		for _, i := range keys[key] {
			if sent != nil {
				result[i].SentBytes = sent
			}
			if received != nil {
				result[i].ReceivedBytes = received
			}
		}
	}
	return result
}
func ParseListeners(output string) ListenerSnapshot {
	r := ListenerSnapshot{Listeners: ParseSockets(output), Summaries: []SocketSummary{}}
	for _, line := range sections(output)["SUMMARIES"] {
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			continue
		}
		address, port := endpoint(f[2])
		if port == nil {
			continue
		}
		sent, received := metric("value:"+f[5], "value:"), metric("value:"+f[6], "value:")
		r.Summaries = append(r.Summaries, SocketSummary{f[0], f[1], normalized(address, f[1]), *port, uintValue(f[3]), uintValue(f[4]), received, sent})
	}
	return r
}
func ConnectionScript(protocol, family string, port uint16) (string, error) {
	protocol = strings.ToLower(protocol)
	flag := ""
	switch protocol {
	case "tcp":
		flag = "t"
	case "udp":
		flag = "u"
	default:
		return "", fmt.Errorf("网络协议无效")
	}
	af := ""
	switch family {
	case "IPv4":
		af = "4"
	case "IPv6":
		af = "6"
	default:
		return "", fmt.Errorf("网络地址族无效")
	}
	filter := fmt.Sprintf("'( sport = :%d )'", port)
	command := fmt.Sprintf("LC_ALL=C; export LC_ALL\necho __ADDRESSES__; ip -o addr show 2>/dev/null\necho __SOCKETS%s__\nss -H -%s%snap state connected %s 2>/dev/null | sed 's/^/%s /'\necho __TCPINFO__\n", af, af, flag, filter, protocol)
	if protocol == "tcp" {
		command += fmt.Sprintf("ss -H -%stinp state connected %s 2>/dev/null\n", af, filter)
	}
	return command, nil
}
