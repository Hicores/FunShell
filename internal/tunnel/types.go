package tunnel

import (
	"errors"
	"strings"
	"unicode"
)

type Profile struct {
	ID           string  `json:"id"`
	ConnectionID string  `json:"connectionId"`
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	BindHost     string  `json:"bindHost"`
	BindPort     int     `json:"bindPort"`
	TargetHost   *string `json:"targetHost"`
	TargetPort   *int    `json:"targetPort"`
	AutoStart    bool    `json:"autoStart"`
}

type Runtime struct {
	ProfileID       string  `json:"profileId"`
	SessionID       string  `json:"sessionId"`
	State           string  `json:"state"`
	BoundPort       int     `json:"boundPort"`
	Connections     uint64  `json:"connections"`
	UploadedBytes   uint64  `json:"uploadedBytes"`
	DownloadedBytes uint64  `json:"downloadedBytes"`
	Error           *string `json:"error"`
}

func validHost(host string) bool {
	return host != "" && len(host) <= 253 && !strings.ContainsAny(host, "/\\\x00") && !strings.ContainsFunc(host, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func (p Profile) Validate() error {
	if strings.TrimSpace(p.Name) == "" || p.ConnectionID == "" || !validHost(p.BindHost) || p.BindPort < 0 || p.BindPort > 65535 {
		return errors.New("隧道名称、连接或绑定地址无效")
	}
	if p.Kind != "local" && p.Kind != "remote" && p.Kind != "dynamic" {
		return errors.New("隧道类型无效")
	}
	if p.Kind != "dynamic" && (p.TargetHost == nil || !validHost(*p.TargetHost) || p.TargetPort == nil || *p.TargetPort < 1 || *p.TargetPort > 65535) {
		return errors.New("隧道目标主机或端口无效")
	}
	return nil
}
