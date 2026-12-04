package sshclient

import (
	"context"
	"errors"
	"strings"
)

const sudoSuccess = "__FUNSHELL_SUDO_SUCCESS__"
const sudoPrompt = "__FUNSHELL_SUDO_PASSWORD__"
const sftpDiscovery = `for candidate in /usr/lib/openssh/sftp-server /usr/lib/ssh/sftp-server /usr/libexec/openssh/sftp-server /usr/libexec/sftp-server; do
  if [ -x "$candidate" ]; then printf '%s\n' "$candidate"; exit 0; fi
done
candidate=$(command -v sftp-server 2>/dev/null || true)
if [ -n "$candidate" ]; then printf '%s\n' "$candidate"; exit 0; fi
printf '%s\n' '__FUNSHELL_SFTP_SERVER_MISSING__' >&2
exit 127`

type sudoContext struct {
	secretID   *string
	sftpServer string
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func (s *sudoContext) prefix() string {
	if s.secretID == nil {
		return "sudo -n -k"
	}
	return "sudo -S -k -p '" + sudoPrompt + "'"
}
func (s *sudoContext) command(command string) string {
	return s.prefix() + " -- sh -c " + shellQuote(command)
}
func (s *sudoContext) payload(secrets SecretSource) ([]byte, error) {
	if s.secretID == nil {
		return nil, nil
	}
	password, err := secrets.Reveal(*s.secretID)
	if err != nil {
		return nil, err
	}
	defer clear(password)
	if len(password) == 0 || strings.ContainsAny(string(password), "\r\n") {
		return nil, errors.New("sudo 密码格式无效")
	}
	return append(append([]byte{}, password...), '\n'), nil
}

func (r repository) prepareSudo(ctx context.Context, p Profile, t *transport) (*sudoContext, error) {
	identity, err := executeTransport(ctx, t, "id -u", nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(identity.Stdout) == "0" {
		return nil, nil
	}
	sudo := &sudoContext{}
	probe, err := executeTransport(ctx, t, "sudo -n -k -- sh -c true && printf '%s\\n' '"+sudoSuccess+"'", nil)
	if err != nil {
		return nil, err
	}
	if !sudoSucceeded(probe) {
		sudo.secretID = p.SudoSecretID
		if sudo.secretID == nil && p.AuthMethod == "password" {
			sudo.secretID = p.SecretID
		}
		if sudo.secretID == nil {
			return nil, sudoError(probe, false)
		}
		input, err := sudo.payload(r.secrets)
		if err != nil {
			return nil, err
		}
		probe, err = executeTransport(ctx, t, sudo.prefix()+" -- sh -c true && printf '%s\\n' '"+sudoSuccess+"'", input)
		clear(input)
		if err != nil {
			return nil, err
		}
		if !sudoSucceeded(probe) {
			return nil, sudoError(probe, true)
		}
	}
	input, err := sudo.payload(r.secrets)
	if err != nil {
		return nil, err
	}
	discovery, err := executeTransport(ctx, t, sudo.command(sftpDiscovery), input)
	clear(input)
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(discovery.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "/") && !strings.ContainsAny(line, " \t\r") {
			sudo.sftpServer = line
			return sudo, nil
		}
	}
	if strings.Contains(discovery.Stderr, "__FUNSHELL_SFTP_SERVER_MISSING__") {
		return nil, errors.New("服务器缺少可由 sudo 启动的 OpenSSH sftp-server")
	}
	return nil, sudoError(discovery, sudo.secretID != nil)
}

func sudoSucceeded(r ExecResult) bool {
	return strings.Contains(r.Stdout, sudoSuccess) || (r.ExitStatus != nil && *r.ExitStatus == 0)
}
func sudoError(r ExecResult, passwordAttempted bool) error {
	text := strings.ToLower(r.Stderr + "\n" + r.Stdout)
	switch {
	case strings.Contains(text, "not found"), strings.Contains(text, "no such file"):
		return errors.New("服务器未安装 sudo")
	case strings.Contains(text, "must have a tty"), strings.Contains(text, "no tty present"), strings.Contains(text, "a terminal is required"):
		return errors.New("服务器 sudo 策略要求 TTY，请允许非交互 sudo")
	case strings.Contains(text, "not in the sudoers"), strings.Contains(text, "may not run sudo"), strings.Contains(text, "is not allowed to run sudo"):
		return errors.New("当前登录用户没有 sudo 权限")
	case passwordAttempted:
		return errors.New("sudo 密码验证失败，请检查连接配置中的 sudo 密码")
	default:
		return errors.New("sudo 需要密码，请填写 sudo 密码或配置 NOPASSWD")
	}
}
