package monitor

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

func sections(output string) map[string][]string {
	result := map[string][]string{}
	current := ""
	for line := range strings.SplitSeq(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "__") && strings.HasSuffix(line, "__") {
			current = strings.Trim(line, "_")
			if result[current] == nil {
				result[current] = []string{}
			}
		} else if current != "" {
			result[current] = append(result[current], line)
		}
	}
	return result
}
func first(lines []string) string {
	if len(lines) > 0 {
		return lines[0]
	}
	return ""
}
func number(s string) float64 {
	v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return max(v, 0)
}
func uintValue(s string) uint64 { v, _ := strconv.ParseUint(s, 10, 64); return v }
func difference(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return 0
}
func fieldsAt(fields []string, i int) string {
	if i < len(fields) {
		return fields[i]
	}
	return ""
}

func ParseProcesses(output string) []Process {
	result := []Process{}
	for line := range strings.SplitSeq(output, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		pid, err := strconv.ParseUint(f[0], 10, 32)
		if err != nil || pid == 0 {
			continue
		}
		rss, err := strconv.ParseUint(f[2], 10, 64)
		if err != nil {
			continue
		}
		result = append(result, Process{uint32(pid), f[1], min(rss, math.MaxUint64/1024) * 1024, number(f[3]), f[4], strings.Join(f[5:], " ")})
	}
	return result
}
func ParseProcessList(output string) []Process {
	s := sections(output)
	rows, ok := s["PROCESSES"]
	if !ok {
		return ParseProcesses(output)
	}
	cpu := map[uint32]float64{}
	for _, line := range s["INTERVAL_CPU"] {
		f := strings.Fields(line)
		if len(f) >= 2 {
			pid, err := strconv.ParseUint(f[0], 10, 32)
			if err == nil {
				cpu[uint32(pid)] = number(f[1])
			}
		}
	}
	result := ParseProcesses(strings.Join(rows, "\n"))
	for i := range result {
		if value, ok := cpu[result[i].PID]; ok {
			result[i].CPUPercent = value
		}
	}
	return result
}
func ParseProcessDetails(output string, pid uint32) ProcessDetails {
	s := sections(output)
	env := map[string]string{}
	for _, line := range s["ENV"] {
		key, value, ok := strings.Cut(line, "=")
		if ok && key != "" {
			env[key] = value
		}
	}
	return ProcessDetails{pid, first(s["NAME"]), first(s["EXE"]), first(s["CWD"]), first(s["CMD"]), env}
}
func ParseSnapshot(output string) Snapshot {
	s := sections(output)
	r := Snapshot{UptimeSeconds: uint64(number(fieldsAt(strings.Fields(first(s["UPTIME"])), 0))), Interfaces: []Interface{}, Filesystems: []Filesystem{}, TopProcesses: []Process{}}
	for i, value := range strings.Fields(first(s["LOAD"])) {
		if i >= 3 {
			break
		}
		r.LoadAverage[i] = number(value)
	}
	cpuSample := func(line string) (uint64, uint64) {
		var total, idle uint64
		f := strings.Fields(line)
		for i := 1; i < len(f) && i <= 8; i++ {
			v := uintValue(f[i])
			total += v
			if i == 4 || i == 5 {
				idle += v
			}
		}
		return total, idle
	}
	at, ai := cpuSample(first(s["CPU_A"]))
	bt, bi := cpuSample(first(s["CPU_B"]))
	total, idle := difference(bt, at), difference(bi, ai)
	if total > 0 {
		r.CPUPercent = math.Round(float64(difference(total, idle))/float64(total)*1000) / 10
	}
	for _, line := range s["PROC"] {
		if value, ok := strings.CutPrefix(line, "__TOP_CPU__"); ok {
			r.CPUPercent = min(number(strings.TrimSpace(value)), 100)
			break
		}
	}
	mem := map[string]uint64{}
	for _, line := range s["MEM"] {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			mem[key] = uintValue(fieldsAt(strings.Fields(value), 0)) * 1024
		}
	}
	r.MemoryTotal = mem["MemTotal"]
	available, ok := mem["MemAvailable"]
	if !ok {
		available = mem["MemFree"]
	}
	r.MemoryUsed = difference(r.MemoryTotal, available)
	r.SwapTotal = mem["SwapTotal"]
	r.SwapUsed = difference(r.SwapTotal, mem["SwapFree"])
	readNet := func(lines []string) map[string][2]uint64 {
		result := map[string][2]uint64{}
		for _, line := range lines {
			name, rest, ok := strings.Cut(line, ":")
			f := strings.Fields(rest)
			if ok && len(f) >= 9 {
				result[strings.TrimSpace(name)] = [2]uint64{uintValue(f[0]), uintValue(f[8])}
			}
		}
		return result
	}
	a, b := readNet(s["NET_A"]), readNet(s["NET_B"])
	elapsed := number(fieldsAt(strings.Fields(first(s["NET_TIME_B"])), 0)) - number(fieldsAt(strings.Fields(first(s["NET_TIME_A"])), 0))
	if elapsed <= 0 {
		elapsed = 0.2
	}
	for name, values := range b {
		old, known := a[name]
		if !known {
			old = values
		}
		r.Interfaces = append(r.Interfaces, Interface{name, values[0], values[1], uint64(float64(difference(values[0], old[0])) / elapsed), uint64(float64(difference(values[1], old[1])) / elapsed)})
	}
	sort.Slice(r.Interfaces, func(i, j int) bool { return r.Interfaces[i].Name < r.Interfaces[j].Name })
	r.DefaultNetworkInterface = defaultInterface(s, b)
	df := s["DF"]
	multiplier := uint64(1)
	if strings.Contains(first(df), "1024-blocks") || strings.Contains(first(df), "1K-blocks") {
		multiplier = 1024
	}
	for _, line := range df {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		if _, err := strconv.ParseUint(f[1], 10, 64); err != nil {
			continue
		}
		r.Filesystems = append(r.Filesystems, Filesystem{f[0], strings.Join(f[5:], " "), uintValue(f[1]) * multiplier, uintValue(f[2]) * multiplier, uintValue(f[3]) * multiplier, number(strings.TrimSuffix(f[4], "%"))})
	}
	seen := map[uint32]bool{}
	for _, p := range ParseProcesses(strings.Join(s["PROC"], "\n")) {
		if !seen[p.PID] {
			r.TopProcesses = append(r.TopProcesses, p)
			seen[p.PID] = true
		}
	}
	return r
}
func defaultInterface(s map[string][]string, interfaces map[string][2]uint64) *string {
	usable := func(name, flags string) bool {
		v, err := strconv.ParseUint(flags, 16, 32)
		_, exists := interfaces[name]
		return err == nil && name != "lo" && exists && v&(1|0x200) == 1
	}
	var selected *string
	metric := uint64(math.MaxUint64)
	for _, line := range s["ROUTE4"] {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" || !usable(f[0], f[3]) {
			continue
		}
		m, err := strconv.ParseUint(f[6], 10, 32)
		if err == nil && m < metric {
			name := f[0]
			selected = &name
			metric = m
		}
	}
	if selected != nil {
		return selected
	}
	for _, line := range s["ROUTE6"] {
		f := strings.Fields(line)
		if len(f) != 10 || f[1] != "00" || f[3] != "00" || !usable(f[9], f[8]) {
			continue
		}
		m, err := strconv.ParseUint(f[5], 16, 32)
		if err == nil && m < metric {
			name := f[9]
			selected = &name
			metric = m
		}
	}
	return selected
}
func ParseSystem(output string, snapshot Snapshot) SystemInfo {
	values := map[string]string{}
	for line := range strings.SplitSeq(output, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			values[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	r := SystemInfo{OperatingSystem: values["os"], Kernel: values["kernel"], KernelVersion: values["kernel_version"], Architecture: values["architecture"], Hostname: values["hostname"], CPUModel: values["cpu_model"], CPUCores: uint32(uintValue(values["cpu_cores"])), Snapshot: snapshot}
	if r.OperatingSystem == "" {
		r.OperatingSystem = "Linux"
	}
	if v := number(values["cpu_mhz"]); v > 0 {
		r.CPUFrequencyMhz = &v
	}
	if v := values["cache"]; v != "" {
		r.Cache = &v
	}
	return r
}
