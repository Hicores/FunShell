package monitor

type Process struct {
	PID         uint32  `json:"pid"`
	User        string  `json:"user"`
	MemoryBytes uint64  `json:"memoryBytes"`
	CPUPercent  float64 `json:"cpuPercent"`
	Name        string  `json:"name"`
	Command     string  `json:"command"`
}
type ProcessDetails struct {
	PID              uint32            `json:"pid"`
	Name             string            `json:"name"`
	Executable       string            `json:"executable"`
	WorkingDirectory string            `json:"workingDirectory"`
	Command          string            `json:"command"`
	Environment      map[string]string `json:"environment"`
}
type Interface struct {
	Name             string `json:"name"`
	ReceivedBytes    uint64 `json:"receivedBytes"`
	TransmittedBytes uint64 `json:"transmittedBytes"`
	ReceiveBps       uint64 `json:"receiveBps"`
	TransmitBps      uint64 `json:"transmitBps"`
}
type Filesystem struct {
	Device       string  `json:"device"`
	MountPoint   string  `json:"mountPoint"`
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Available    uint64  `json:"available"`
	UsagePercent float64 `json:"usagePercent"`
}
type Snapshot struct {
	UptimeSeconds           uint64       `json:"uptimeSeconds"`
	LoadAverage             [3]float64   `json:"loadAverage"`
	CPUPercent              float64      `json:"cpuPercent"`
	MemoryTotal             uint64       `json:"memoryTotal"`
	MemoryUsed              uint64       `json:"memoryUsed"`
	SwapTotal               uint64       `json:"swapTotal"`
	SwapUsed                uint64       `json:"swapUsed"`
	Interfaces              []Interface  `json:"interfaces"`
	DefaultNetworkInterface *string      `json:"defaultNetworkInterface"`
	Filesystems             []Filesystem `json:"filesystems"`
	TopProcesses            []Process    `json:"topProcesses"`
}
type SystemInfo struct {
	OperatingSystem string   `json:"operatingSystem"`
	Kernel          string   `json:"kernel"`
	KernelVersion   string   `json:"kernelVersion"`
	Architecture    string   `json:"architecture"`
	Hostname        string   `json:"hostname"`
	CPUModel        string   `json:"cpuModel"`
	CPUCores        uint32   `json:"cpuCores"`
	CPUFrequencyMhz *float64 `json:"cpuFrequencyMhz"`
	Cache           *string  `json:"cache"`
	Snapshot        Snapshot `json:"snapshot"`
}
type Socket struct {
	Protocol      string  `json:"protocol"`
	AddressFamily string  `json:"addressFamily"`
	InterfaceName *string `json:"interfaceName"`
	State         string  `json:"state"`
	LocalAddress  string  `json:"localAddress"`
	LocalPort     *uint16 `json:"localPort"`
	RemoteAddress string  `json:"remoteAddress"`
	RemotePort    *uint16 `json:"remotePort"`
	PID           *uint32 `json:"pid"`
	Process       *string `json:"process"`
	ReceivedBytes *uint64 `json:"receivedBytes"`
	SentBytes     *uint64 `json:"sentBytes"`
}
type SocketSummary struct {
	Protocol        string  `json:"protocol"`
	AddressFamily   string  `json:"addressFamily"`
	LocalAddress    string  `json:"localAddress"`
	LocalPort       uint16  `json:"localPort"`
	ConnectionCount uint64  `json:"connectionCount"`
	IPCount         uint64  `json:"ipCount"`
	ReceivedBps     *uint64 `json:"receivedBps"`
	SentBps         *uint64 `json:"sentBps"`
}
type ListenerSnapshot struct {
	Listeners []Socket        `json:"listeners"`
	Summaries []SocketSummary `json:"summaries"`
}
type RouteTrace struct {
	Target string `json:"target"`
	Remote bool   `json:"remote"`
	Output string `json:"output"`
}
