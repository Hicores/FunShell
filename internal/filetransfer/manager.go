package filetransfer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"funshell/internal/persistence"
	"funshell/internal/remotefiles"
	"funshell/internal/sshclient"
	"github.com/google/uuid"
	"github.com/pkg/sftp"
)

type Event struct {
	SessionID   string `json:"sessionId"`
	TaskID      string `json:"taskId"`
	Direction   string `json:"direction"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Transferred int64  `json:"transferred"`
	Total       int64  `json:"total"`
	State       string `json:"state"`
	UpdatedAt   string `json:"updatedAt"`
	Viewed      bool   `json:"viewed"`
}
type Manager struct {
	SSH   *sshclient.Manager
	DB    *persistence.Database
	Emit  sshclient.EventSink
	mu    sync.Mutex
	tasks map[string]context.CancelFunc
}

func New(ssh *sshclient.Manager, db *persistence.Database, emit sshclient.EventSink) *Manager {
	if emit == nil {
		emit = func(string, any) {}
	}
	return &Manager{SSH: ssh, DB: db, Emit: emit, tasks: map[string]context.CancelFunc{}}
}
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	cancel := m.tasks[id]
	m.mu.Unlock()
	if cancel == nil {
		return errors.New("传输任务已结束或不存在")
	}
	cancel()
	return nil
}
func (m *Manager) publish(e Event) error {
	e.UpdatedAt = persistence.Now()
	if e.State != "running" || e.Transferred == 0 {
		if err := m.DB.Exec(`INSERT INTO transfer_history(session_id,task_id,direction,source,destination,transferred,total,state,updated_at,viewed) VALUES(?,?,?,?,?,?,?,?,?,0)
ON CONFLICT(task_id) DO UPDATE SET transferred=excluded.transferred,total=excluded.total,state=excluded.state,updated_at=excluded.updated_at,viewed=0`, e.SessionID, e.TaskID, e.Direction, e.Source, e.Destination, max(e.Transferred, 0), max(e.Total, 0), e.State, e.UpdatedAt); err != nil {
			return err
		}
	}
	m.Emit("transfer-progress", e)
	return nil
}
func (m *Manager) run(parent context.Context, id, direction, source, destination string, total int64, copy func(context.Context, func(int64)) error) (taskID string, err error) {
	ctx, cancel, err := m.SSH.Context(parent, id)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return "", err
	}
	defer cancel()
	taskID = uuid.NewString()
	e := Event{SessionID: id, TaskID: taskID, Direction: direction, Source: source, Destination: destination, Total: total, State: "running"}
	m.mu.Lock()
	m.tasks[taskID] = cancel
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.tasks, taskID); m.mu.Unlock() }()
	if err = m.publish(e); err != nil {
		return taskID, err
	}
	var progressMu sync.Mutex
	last := time.Now()
	progress := func(n int64) {
		progressMu.Lock()
		defer progressMu.Unlock()
		e.Transferred += n
		if time.Since(last) >= 100*time.Millisecond {
			_ = m.publish(e)
			last = time.Now()
		}
	}
	err = copy(ctx, progress)
	if ctx.Err() != nil {
		err = ctx.Err()
		e.State = "canceled"
	} else if err != nil {
		e.State = "error"
	} else {
		e.State = "completed"
	}
	if saveErr := m.publish(e); err == nil {
		err = saveErr
	}
	return taskID, err
}

// Fixed workers claim offsets lazily. Memory and outstanding requests stay
// bounded for very large files, while both directions avoid an RTT per packet.
func copyParallel(ctx context.Context, reader io.ReaderAt, writer io.WriterAt, total int64, progress func(int64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var next atomic.Int64
	var jobs sync.WaitGroup
	var once sync.Once
	var failure error
	for range 32 {
		jobs.Go(func() {
			buffer := make([]byte, 32*1024)
			for {
				if ctx.Err() != nil {
					return
				}
				offset := next.Add(int64(len(buffer))) - int64(len(buffer))
				if offset >= total {
					return
				}
				chunk := buffer[:min(int64(len(buffer)), total-offset)]
				n, err := reader.ReadAt(chunk, offset)
				if err == io.EOF && n == len(chunk) {
					err = nil
				}
				if err == nil && n != len(chunk) {
					err = io.ErrUnexpectedEOF
				}
				if err == nil {
					n, err = writer.WriteAt(chunk, offset)
					if err == nil && n != len(chunk) {
						err = io.ErrShortWrite
					}
				}
				if err != nil {
					once.Do(func() { failure = err; cancel() })
					return
				}
				progress(int64(len(chunk)))
			}
		})
	}
	jobs.Wait()
	if failure != nil {
		return failure
	}
	return ctx.Err()
}

func checkLocal(p string) (os.FileInfo, error) {
	if !filepath.IsAbs(p) {
		return nil, errors.New("请选择本地绝对路径")
	}
	info, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errors.New("不支持上传符号链接或特殊文件")
	}
	return info, nil
}

type UploadInfo struct {
	Directory bool `json:"directory"`
	FileCount int  `json:"fileCount"`
}
type directoryPlan struct {
	dirs  []string
	files []string
	total int64
}

func scan(ctx context.Context, root string) (directoryPlan, error) {
	plan := directoryPlan{}
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := checkLocal(p)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			plan.dirs = append(plan.dirs, relative)
		} else {
			if info.Size() > math.MaxInt64-plan.total {
				return errors.New("文件夹总大小超出限制")
			}
			plan.total += info.Size()
			plan.files = append(plan.files, relative)
		}
		return nil
	})
	return plan, err
}
func Inspect(ctx context.Context, p string) (UploadInfo, error) {
	info, err := checkLocal(p)
	if err != nil {
		return UploadInfo{}, err
	}
	if !info.IsDir() {
		return UploadInfo{false, 1}, nil
	}
	plan, err := scan(ctx, p)
	return UploadInfo{true, len(plan.files)}, err
}
func uploadFile(ctx context.Context, c *sftp.Client, local, remote string, progress func(int64)) error {
	info, err := checkLocal(local)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("上传对象不是普通文件")
	}
	in, err := os.Open(local)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := c.OpenFile(remote, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return err
	}
	err = copyParallel(ctx, in, out, info.Size(), progress)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func (m *Manager) Upload(ctx context.Context, id, local, remote string) (string, error) {
	if err := remotefiles.ValidatePath(remote); err != nil {
		return "", err
	}
	info, err := checkLocal(local)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("上传对象不是普通文件")
	}
	return m.run(ctx, id, "upload", local, remote, info.Size(), func(ctx context.Context, progress func(int64)) error {
		channel, err := m.SSH.OpenSFTP(ctx, id)
		if err != nil {
			return err
		}
		defer channel.Close()
		return uploadFile(ctx, channel.Client, local, remote, progress)
	})
}
func (m *Manager) UploadDirectory(ctx context.Context, id, local, remote string, confirmed bool) error {
	if err := remotefiles.ValidatePath(remote); err != nil {
		return err
	}
	lifecycle, cancel, err := m.SSH.Context(ctx, id)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return err
	}
	defer cancel()
	info, err := checkLocal(local)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("上传对象不是文件夹")
	}
	plan, err := scan(lifecycle, local)
	if err != nil {
		return err
	}
	if len(plan.files) > 64 && !confirmed {
		return errors.New("文件夹包含超过 64 个文件，请确认后再上传")
	}
	_, err = m.run(lifecycle, id, "upload", local, remote, plan.total, func(ctx context.Context, progress func(int64)) error {
		channel, err := m.SSH.OpenSFTP(ctx, id)
		if err != nil {
			return err
		}
		defer channel.Close()
		c := channel.Client
		for _, relative := range plan.dirs {
			if err := ctx.Err(); err != nil {
				return err
			}
			destination := path.Join(remote, filepath.ToSlash(relative))
			if err := c.Mkdir(destination); err != nil {
				info, statErr := c.Lstat(destination)
				if statErr != nil {
					return statErr
				}
				if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
					return errors.New("目标目录已存在同名文件或符号链接")
				}
			}
		}
		for _, relative := range plan.files {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := uploadFile(ctx, c, filepath.Join(local, relative), path.Join(remote, filepath.ToSlash(relative)), progress); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
func (m *Manager) Download(ctx context.Context, id, remote, local string) (string, error) {
	if err := remotefiles.ValidatePath(remote); err != nil {
		return "", err
	}
	if !filepath.IsAbs(local) || strings.ContainsRune(local, 0) {
		return "", errors.New("请选择本地绝对路径")
	}
	channel, err := m.SSH.OpenSFTP(ctx, id)
	if err != nil {
		return "", err
	}
	defer channel.Close()
	info, err := channel.Client.Stat(remote)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("下载对象不是普通文件")
	}
	return m.run(ctx, id, "download", remote, local, info.Size(), func(ctx context.Context, progress func(int64)) error {
		// The transfer context, rather than the outer metadata context, owns IO.
		stop := context.AfterFunc(ctx, func() { channel.Close() })
		defer stop()
		in, err := channel.Client.Open(remote)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(local), 0700); err != nil {
			return err
		}
		out, err := os.CreateTemp(filepath.Dir(local), ".funshell-*.part")
		if err != nil {
			return err
		}
		temporary := out.Name()
		defer os.Remove(temporary)
		defer out.Close()
		if err := copyParallel(ctx, in, out, info.Size(), progress); err != nil {
			return err
		}
		if err := in.Close(); err != nil {
			return err
		}
		if err := out.Sync(); err != nil {
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return os.Rename(temporary, local)
	})
}
