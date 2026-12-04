package monitor

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"funshell/internal/sshclient"
)

//go:embed scripts/snapshot.sh
var SnapshotScript string

//go:embed scripts/system.sh
var SystemScript string

//go:embed scripts/processes.sh
var ProcessScript string

//go:embed scripts/listeners.sh
var ListenerScript string

type Service struct{ SSH *sshclient.Manager }

func (s Service) run(ctx context.Context, id, script string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := s.SSH.Execute(ctx, id, sshclient.MonitorRole, strings.ReplaceAll(script, "\r\n", "\n"), true)
	if err != nil {
		return "", err
	}
	if r.ExitStatus != nil && *r.ExitStatus != 0 {
		detail := strings.TrimSpace(r.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(r.Stdout)
		}
		if detail == "" {
			detail = fmt.Sprintf("远端命令退出码 %d", *r.ExitStatus)
		}
		return "", errors.New(detail)
	}
	return r.Stdout, nil
}
func (s Service) Snapshot(ctx context.Context, id string) (Snapshot, error) {
	output, err := s.run(ctx, id, SnapshotScript)
	return ParseSnapshot(output), err
}
func (s Service) System(ctx context.Context, id string) (SystemInfo, error) {
	snapshot, err := s.Snapshot(ctx, id)
	if err != nil {
		return SystemInfo{}, err
	}
	output, err := s.run(ctx, id, SystemScript)
	return ParseSystem(output, snapshot), err
}
func (s Service) Processes(ctx context.Context, id string) ([]Process, error) {
	output, err := s.run(ctx, id, ProcessScript)
	return ParseProcessList(output), err
}
func (s Service) ProcessDetails(ctx context.Context, id string, pid uint32) (ProcessDetails, error) {
	if pid == 0 {
		return ProcessDetails{}, errors.New("PID 无效")
	}
	script := fmt.Sprintf("LC_ALL=C; export LC_ALL\nif [ ! -d /proc/%d ]; then printf '进程不存在\\n' >&2; exit 1; fi\necho __NAME__; cat /proc/%d/comm 2>/dev/null\necho __EXE__; readlink /proc/%d/exe 2>/dev/null\necho __CWD__; readlink /proc/%d/cwd 2>/dev/null\necho __CMD__; tr '\\0' ' ' </proc/%d/cmdline 2>/dev/null; echo\necho __ENV__; tr '\\0' '\\n' </proc/%d/environ 2>/dev/null\ntrue\n", pid, pid, pid, pid, pid, pid)
	output, err := s.run(ctx, id, script)
	return ParseProcessDetails(output, pid), err
}
func (s Service) Terminate(ctx context.Context, id string, pid uint32, force bool) error {
	if pid <= 1 {
		return errors.New("不允许终止该系统进程")
	}
	signal := "TERM"
	if force {
		signal = "KILL"
	}
	_, err := s.run(ctx, id, fmt.Sprintf("kill -%s %d", signal, pid))
	return err
}
func (s Service) Listeners(ctx context.Context, id string) (ListenerSnapshot, error) {
	output, err := s.run(ctx, id, ListenerScript)
	return ParseListeners(output), err
}
func (s Service) Connections(ctx context.Context, id, protocol, family string, port uint16) ([]Socket, error) {
	script, err := ConnectionScript(protocol, family, port)
	if err != nil {
		return nil, err
	}
	output, err := s.run(ctx, id, script)
	return ParseSockets(output), err
}
func validTarget(target string) bool {
	if target == "" || len(target) > 253 {
		return false
	}
	for _, r := range target {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".:-[]_", r) {
			continue
		}
		return false
	}
	return !strings.HasPrefix(target, "-")
}
func (s Service) Trace(ctx context.Context, id, target string, remote bool) (RouteTrace, error) {
	r := RouteTrace{Target: target, Remote: remote}
	if !validTarget(target) {
		return r, errors.New("路由追踪目标格式无效")
	}
	if remote {
		if id == "" {
			return r, errors.New("远端路由追踪需要活动会话")
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		quoted := "'" + target + "'"
		result, err := s.SSH.Execute(ctx, id, sshclient.MonitorRole, "LC_ALL=C; export LC_ALL\nif command -v tracepath >/dev/null 2>&1; then tracepath -n "+quoted+"; elif command -v traceroute >/dev/null 2>&1; then traceroute -n -w 1 -m 30 "+quoted+"; else echo TRACE_TOOL_MISSING; exit 127; fi", true)
		if err != nil {
			return r, err
		}
		if strings.Contains(result.Stdout, "TRACE_TOOL_MISSING") {
			return r, errors.New("服务器未安装 tracepath 或 traceroute")
		}
		r.Output = result.Stdout + result.Stderr
		return r, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tracert", "-d", "-w", "1500", target)
	hideProcess(cmd)
	output, err := cmd.CombinedOutput()
	r.Output = strings.ToValidUTF8(string(output), "�")
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	return r, err
}
