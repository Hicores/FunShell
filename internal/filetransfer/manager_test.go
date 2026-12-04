package filetransfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

type parallelFile struct {
	mu   sync.Mutex
	data []byte
}

func (f *parallelFile) WriteAt(data []byte, offset int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copy(f.data[offset:], data)
	return len(data), nil
}

type countedReader struct {
	reader  io.ReaderAt
	entered atomic.Int64
	release chan struct{}
	once    sync.Once
}

func (r *countedReader) ReadAt(data []byte, offset int64) (int, error) {
	if r.entered.Add(1) == 2 {
		r.once.Do(func() { close(r.release) })
	}
	<-r.release
	return r.reader.ReadAt(data, offset)
}
func TestParallelTransferPreservesContentAndUsesConcurrentOffsets(t *testing.T) {
	data := bytes.Repeat([]byte("pipeline\x00"), 25000)
	output := &parallelFile{data: make([]byte, len(data))}
	reader := &countedReader{reader: bytes.NewReader(data), release: make(chan struct{})}
	var transferred atomic.Int64
	if err := copyParallel(context.Background(), reader, output, int64(len(data)), func(n int64) { transferred.Add(n) }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, output.data) || transferred.Load() != int64(len(data)) {
		t.Fatal("parallel copy corrupted data or progress")
	}
}
func TestParallelTransferRejectsShortSourceAndCancellation(t *testing.T) {
	output := &parallelFile{data: make([]byte, 65536)}
	if err := copyParallel(context.Background(), bytes.NewReader([]byte("short")), output, 65536, func(int64) {}); err == nil {
		t.Fatal("short source accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyParallel(ctx, bytes.NewReader(output.data), output, 65536, func(int64) {}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}
func TestDirectoryScanKeepsEmptyDirectoriesAndRejectsSpecialEntries(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "子目录", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "子目录", "file.txt"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := scan(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.dirs) != 3 || len(plan.files) != 1 || plan.total != 4 {
		t.Fatal("directory plan lost structure or size")
	}
	info, err := Inspect(context.Background(), root)
	if err != nil || !info.Directory || info.FileCount != 1 {
		t.Fatal("incorrect upload inspection")
	}
	if err := os.Symlink(filepath.Join(root, "子目录"), filepath.Join(root, "link")); err == nil {
		if _, err := scan(context.Background(), root); err == nil {
			t.Fatal("directory symlink was followed")
		}
	}
}
