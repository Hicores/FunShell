package remotefiles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"funshell/internal/sshclient"
	"github.com/pkg/sftp"
)

const maxText = 5 * 1024 * 1024

type Service struct{ SSH *sshclient.Manager }
type Entry struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	Kind        string  `json:"kind"`
	LinkTarget  *string `json:"linkTarget"`
	Size        int64   `json:"size"`
	Modified    *int64  `json:"modified"`
	Permissions *uint32 `json:"permissions"`
	User        *string `json:"user"`
	Group       *string `json:"group"`
	UserID      *uint32 `json:"userId"`
	GroupID     *uint32 `json:"groupId"`
}
type Identity struct {
	Name string `json:"name"`
	ID   uint32 `json:"id"`
}
type Identities struct {
	Users  []Identity `json:"users"`
	Groups []Identity `json:"groups"`
}
type Text struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Size    int    `json:"size"`
}

func ValidatePath(p string) error {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\r\n") {
		return errors.New("必须使用有效的远程绝对路径")
	}
	return nil
}
func mutablePath(p string) error {
	if err := ValidatePath(p); err != nil {
		return err
	}
	if path.Clean(p) == "/" {
		return errors.New("操作对象不能是远程根目录")
	}
	return nil
}
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func (s Service) with(ctx context.Context, id, p string, action func(*sftp.Client) error) error {
	if err := ValidatePath(p); err != nil {
		return err
	}
	channel, err := s.SSH.OpenSFTP(ctx, id)
	if err != nil {
		return err
	}
	defer channel.Close()
	return action(channel.Client)
}

func readBounded(c *sftp.Client, p string, limit int64) ([]byte, error) {
	f, err := c.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("只能读取普通文件")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("文件超过 %d 字节限制", limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("文件读取期间超过大小限制")
	}
	return data, nil
}
func parseIdentities(data []byte) []Identity {
	result := []Identity{}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 3 || fields[0] == "" || strings.HasPrefix(fields[0], "#") || seen[fields[0]] {
			continue
		}
		id, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil {
			continue
		}
		seen[fields[0]] = true
		result = append(result, Identity{fields[0], uint32(id)})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ID == result[j].ID {
			return result[i].Name < result[j].Name
		}
		return result[i].ID < result[j].ID
	})
	return result
}
func identityMap(list []Identity) map[uint32]string {
	result := map[uint32]string{}
	for _, i := range list {
		if _, ok := result[i.ID]; !ok {
			result[i.ID] = i.Name
		}
	}
	return result
}
func (s Service) identities(ctx context.Context, id string, c *sftp.Client) Identities {
	users, _ := readBounded(c, "/etc/passwd", maxText)
	groups, _ := readBounded(c, "/etc/group", maxText)
	result := Identities{parseIdentities(users), parseIdentities(groups)}
	if len(result.Users) == 0 || len(result.Groups) == 0 {
		fallback, err := s.SSH.Execute(ctx, id, sshclient.FileRole, "LC_ALL=C; export LC_ALL; printf '%s\\n' '__FUNSHELL_USERS__'; getent passwd 2>/dev/null; printf '%s\\n' '__FUNSHELL_GROUPS__'; getent group 2>/dev/null", true)
		if err == nil {
			_, rest, ok := strings.Cut(fallback.Stdout, "__FUNSHELL_USERS__\n")
			if ok {
				u, g, ok := strings.Cut(rest, "__FUNSHELL_GROUPS__\n")
				if ok {
					if len(result.Users) == 0 {
						result.Users = parseIdentities([]byte(u))
					}
					if len(result.Groups) == 0 {
						result.Groups = parseIdentities([]byte(g))
					}
				}
			}
		}
	}
	return result
}
func (s Service) Identities(ctx context.Context, id string) (Identities, error) {
	var result Identities
	err := s.with(ctx, id, "/", func(c *sftp.Client) error {
		result = s.identities(ctx, id, c)
		if len(result.Users) == 0 || len(result.Groups) == 0 {
			return errors.New("服务器未返回可用的用户或用户组")
		}
		return nil
	})
	return result, err
}
func (s Service) List(ctx context.Context, id, p string) ([]Entry, error) {
	result := []Entry{}
	err := s.with(ctx, id, p, func(c *sftp.Client) error {
		entries, err := c.ReadDirContext(ctx, p)
		if err != nil {
			return err
		}
		identities := s.identities(ctx, id, c)
		users, groups := identityMap(identities.Users), identityMap(identities.Groups)
		// NSS/LDAP identities may be absent from the local passwd/group files.
		// Only ask getent for IDs missing from the SFTP-loaded maps.
		missingUsers, missingGroups := map[uint32]bool{}, map[uint32]bool{}
		for _, info := range entries {
			if stat, ok := info.Sys().(*sftp.FileStat); ok {
				if users[stat.UID] == "" {
					missingUsers[stat.UID] = true
				}
				if groups[stat.GID] == "" {
					missingGroups[stat.GID] = true
				}
			}
		}
		if len(missingUsers)+len(missingGroups) > 0 {
			ids := func(values map[uint32]bool) string {
				var result []string
				for id := range values {
					result = append(result, strconv.FormatUint(uint64(id), 10))
				}
				sort.Strings(result)
				return strings.Join(result, " ")
			}
			command := "printf '%s\\n' '__FUNSHELL_USERS__'; for id in " + ids(missingUsers) + "; do getent passwd \"$id\" 2>/dev/null; done; printf '%s\\n' '__FUNSHELL_GROUPS__'; for id in " + ids(missingGroups) + "; do getent group \"$id\" 2>/dev/null; done"
			fallback, execErr := s.SSH.Execute(ctx, id, sshclient.FileRole, command, true)
			if execErr == nil {
				_, rest, ok := strings.Cut(fallback.Stdout, "__FUNSHELL_USERS__\n")
				if ok {
					u, g, _ := strings.Cut(rest, "__FUNSHELL_GROUPS__\n")
					for uid, name := range identityMap(parseIdentities([]byte(u))) {
						users[uid] = name
					}
					for gid, name := range identityMap(parseIdentities([]byte(g))) {
						groups[gid] = name
					}
				}
			}
		}
		for _, info := range entries {
			if info.Name() == "." || info.Name() == ".." {
				continue
			}
			e := Entry{Name: info.Name(), Path: path.Join(p, info.Name()), Kind: "other", Size: info.Size()}
			switch {
			case info.IsDir():
				e.Kind = "directory"
			case info.Mode()&os.ModeSymlink != 0:
				e.Kind = "symlink"
				target, err := c.ReadLink(e.Path)
				if err == nil {
					e.LinkTarget = &target
				}
			case info.Mode().IsRegular():
				e.Kind = "file"
			}
			if stat, ok := info.Sys().(*sftp.FileStat); ok {
				mode, modified, uid, gid := stat.Mode, int64(stat.Mtime), stat.UID, stat.GID
				e.Permissions = &mode
				e.Modified = &modified
				e.UserID = &uid
				e.GroupID = &gid
				u, g := users[uid], groups[gid]
				if u == "" {
					u = strconv.FormatUint(uint64(uid), 10)
				}
				if g == "" {
					g = strconv.FormatUint(uint64(gid), 10)
				}
				e.User = &u
				e.Group = &g
			}
			result = append(result, e)
		}
		sort.Slice(result, func(i, j int) bool {
			if (result[i].Kind == "directory") != (result[j].Kind == "directory") {
				return result[i].Kind == "directory"
			}
			return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
		})
		return nil
	})
	return result, err
}
func (s Service) ReadText(ctx context.Context, id, p string) (Text, error) {
	result := Text{Path: p}
	err := s.with(ctx, id, p, func(c *sftp.Client) error {
		data, err := readBounded(c, p, maxText)
		if err != nil {
			return err
		}
		prefix := data[:min(len(data), 4096)]
		if strings.ContainsRune(string(prefix), 0) {
			return errors.New("检测到二进制文件")
		}
		if !utf8.Valid(data) {
			return errors.New("文件不是有效 UTF-8 文本")
		}
		result.Content = string(data)
		result.Size = len(data)
		return nil
	})
	return result, err
}
func (s Service) WriteText(ctx context.Context, id, p, content string) error {
	if len(content) > maxText {
		return errors.New("文本编辑器仅保存 5 MiB 以内的文件")
	}
	if err := mutablePath(p); err != nil {
		return err
	}
	return s.with(ctx, id, p, func(c *sftp.Client) error {
		f, err := c.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, strings.NewReader(content))
		closed := f.Close()
		if err != nil {
			return err
		}
		return closed
	})
}
func (s Service) Create(ctx context.Context, id, p string, directory bool) error {
	if err := mutablePath(p); err != nil {
		return err
	}
	return s.with(ctx, id, p, func(c *sftp.Client) error {
		if directory {
			return c.Mkdir(p)
		}
		f, err := c.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if err != nil {
			return err
		}
		return f.Close()
	})
}
func (s Service) Rename(ctx context.Context, id, from, to string) error {
	if err := mutablePath(from); err != nil {
		return err
	}
	if err := mutablePath(to); err != nil {
		return err
	}
	return s.with(ctx, id, from, func(c *sftp.Client) error { return c.Rename(from, to) })
}
func (s Service) Delete(ctx context.Context, id, p string, directory, recursive bool) error {
	if err := mutablePath(p); err != nil {
		return err
	}
	if recursive {
		return s.command(ctx, id, "删除", "rm -rf -- "+Quote(p))
	}
	return s.with(ctx, id, p, func(c *sftp.Client) error {
		if directory {
			return c.RemoveDirectory(p)
		}
		return c.Remove(p)
	})
}
func (s Service) Chmod(ctx context.Context, id, p string, mode uint32, recursive bool) error {
	if mode > 07777 {
		return errors.New("权限值无效")
	}
	if err := mutablePath(p); err != nil {
		return err
	}
	// Use the POSIX mode directly so setuid/setgid/sticky bits retain their meaning.
	flag := ""
	if recursive {
		flag = "-R "
	}
	return s.command(ctx, id, "修改权限", fmt.Sprintf("chmod %s-- %05o %s", flag, mode, Quote(p)))
}
func (s Service) Chown(ctx context.Context, id, p, owner, group string, recursive bool) error {
	if err := mutablePath(p); err != nil {
		return err
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(group) == "" || strings.ContainsAny(owner+group, ":\x00\r\n") {
		return errors.New("所有者和用户组无效")
	}
	flag := ""
	if recursive {
		flag = "-hR "
	}
	return s.command(ctx, id, "修改所有者", "chown "+flag+"-- "+Quote(owner+":"+group)+" "+Quote(p))
}

const success = "__FUNSHELL_FILE_SUCCESS__"

func CheckResult(action string, r sshclient.ExecResult) error {
	for line := range strings.SplitSeq(r.Stdout, "\n") {
		if line == success {
			return nil
		}
	}
	if r.ExitStatus != nil && *r.ExitStatus == 0 {
		return nil
	}
	detail := strings.TrimSpace(r.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(r.Stdout)
	}
	if detail == "" {
		if r.ExitStatus != nil {
			detail = fmt.Sprintf("远端命令退出码 %d", *r.ExitStatus)
		} else {
			detail = "服务器未返回退出状态或错误详情"
		}
	}
	return fmt.Errorf("%s失败: %s", action, detail)
}
func (s Service) command(ctx context.Context, id, action, command string) error {
	r, err := s.SSH.Execute(ctx, id, sshclient.FileRole, "LC_ALL=C; export LC_ALL; "+command+" && printf '%s\\n' '"+success+"'", true)
	if err != nil {
		return err
	}
	return CheckResult(action, r)
}
