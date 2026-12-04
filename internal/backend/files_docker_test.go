package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"funshell/internal/filetransfer"
	"funshell/internal/persistence"
	"funshell/internal/portable"
	"funshell/internal/remotefiles"
	"funshell/internal/sshclient"
)

func TestDockerFileOperationsAndTransfers(t *testing.T) {
	if os.Getenv("FUNSHELL_DOCKER_SSH") != "1" {
		t.Skip("run scripts/test-go-ssh.ps1")
	}
	for _, fixture := range []struct {
		name string
		port int
		sudo bool
	}{{"debian", 2222, false}, {"alpine", 2223, false}, {"rocky", 2224, false}, {"sudo", 2222, true}} {
		t.Run(fixture.name, func(t *testing.T) {
			paths, err := portable.At(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			events := []filetransfer.Event{}
			s, err := Open(paths, func(name string, data any) {
				if e, ok := data.(filetransfer.Event); ok {
					mu.Lock()
					events = append(events, e)
					mu.Unlock()
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.ServiceShutdown()
			user, password := "root", "FunShellTest!234"
			if fixture.sudo {
				user, password = "funshellsudo", "FunShellSudo!234"
			}
			profile := call(t, s, "save_connection", map[string]any{"input": map[string]any{"name": "File fixture", "host": "127.0.0.1", "port": fixture.port, "username": user, "authMethod": "password", "password": password, "useSudo": fixture.sudo, "connectTimeoutSeconds": 5}}).(persistence.Row)
			request, _ := json.Marshal(map[string]any{"connectionId": profile["id"], "requestedSessionId": "files"})
			_, err = s.Invoke("connect_session", request)
			var hostKey *sshclient.HostKeyError
			if errors.As(err, &hostKey) {
				call(t, s, "trust_host_key", map[string]any{"info": hostKey.Info})
				_, err = s.Invoke("connect_session", request)
			}
			if err != nil {
				t.Fatal(err)
			}
			root := fmt.Sprintf("/tmp/funshell-go-files-%d", time.Now().UnixNano())
			defer s.files.Delete(context.Background(), "files", root, true, true)
			invoke := func(command string, args map[string]any) any {
				if args == nil {
					args = map[string]any{}
				}
				args["sessionId"] = "files"
				return call(t, s, command, args)
			}
			invoke("create_remote_directory", map[string]any{"path": root})
			textPath := root + "/it's 中文.txt"
			invoke("create_remote_file", map[string]any{"path": textPath})
			invoke("write_remote_text", map[string]any{"path": textPath, "content": "hello 中文\nline 2\n"})
			text := invoke("read_remote_text", map[string]any{"path": textPath}).(remotefiles.Text)
			if text.Content != "hello 中文\nline 2\n" {
				t.Fatal("text round trip changed content")
			}
			invoke("chmod_remote_path", map[string]any{"path": textPath, "mode": 0640})
			entries := invoke("list_remote_files", map[string]any{"path": root}).([]remotefiles.Entry)
			if len(entries) != 1 || entries[0].Name != "it's 中文.txt" || entries[0].User == nil || *entries[0].User != "root" || *entries[0].Permissions&0777 != 0640 {
				encoded, _ := json.Marshal(entries)
				t.Fatalf("metadata mismatch: %s", encoded)
			}
			identities := invoke("list_remote_identities", nil).(remotefiles.Identities)
			if len(identities.Users) == 0 || identities.Users[0].ID != 0 {
				t.Fatal("identities missing")
			}
			invoke("chown_remote_path", map[string]any{"path": textPath, "owner": "root", "group": "root"})
			invoke("chown_remote_path", map[string]any{"path": textPath, "owner": "root", "group": "39999"})
			unknown := invoke("list_remote_files", map[string]any{"path": root}).([]remotefiles.Entry)
			if unknown[0].Group == nil || *unknown[0].Group != "39999" {
				t.Fatal("unresolved NSS identity did not retain its numeric fallback")
			}
			invoke("chown_remote_path", map[string]any{"path": textPath, "owner": "root", "group": "root"})
			invoke("rename_remote_path", map[string]any{"from": textPath, "to": root + "/renamed.txt"})
			textPath = root + "/renamed.txt"
			// Binary/oversize rejection and symlink metadata must use SFTP, not a shell
			// parser which can be confused by spaces and newlines in filenames.
			_, err = s.sessions.Execute(context.Background(), "files", sshclient.FileRole, "ln -s renamed.txt "+remotefiles.Quote(root+"/link")+"; printf '\\000binary' > "+remotefiles.Quote(root+"/binary")+"; truncate -s 5242881 "+remotefiles.Quote(root+"/large"), true)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{root + "/binary", root + "/large"} {
				if _, err := s.files.ReadText(context.Background(), "files", p); err == nil {
					t.Fatal("invalid editor input accepted")
				}
			}
			entries = invoke("list_remote_files", map[string]any{"path": root}).([]remotefiles.Entry)
			found := false
			for _, e := range entries {
				if e.Name == "link" {
					found = e.Kind == "symlink" && e.LinkTarget != nil && *e.LinkTarget == "renamed.txt"
				}
			}
			if !found {
				t.Fatal("symlink target missing")
			}
			archive := root + "/renamed.tar.gz"
			invoke("create_remote_archive", map[string]any{"sourcePath": textPath, "archivePath": archive})
			invoke("extract_remote_archive", map[string]any{"archivePath": archive, "destinationPath": root + "/unpacked"})
			if text := invoke("read_remote_text", map[string]any{"path": root + "/unpacked/renamed.txt"}).(remotefiles.Text); text.Content != "hello 中文\nline 2\n" {
				t.Fatal("archive lost relative entry")
			}
			local := filepath.Join(t.TempDir(), "source.bin")
			data := bytes.Repeat([]byte("pipeline\x00中文"), 350000)
			if err := os.WriteFile(local, data, 0600); err != nil {
				t.Fatal(err)
			}
			invoke("upload_remote_file", map[string]any{"localPath": local, "remotePath": root + "/transfer.bin"})
			destination := filepath.Join(t.TempDir(), "download.bin")
			invoke("download_remote_file", map[string]any{"remotePath": root + "/transfer.bin", "localPath": destination})
			actual, err := os.ReadFile(destination)
			if err != nil || !bytes.Equal(actual, data) {
				t.Fatal("pipelined round trip corrupted data")
			}
			folder := t.TempDir()
			if err := os.MkdirAll(filepath.Join(folder, "nested", "empty"), 0700); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(folder, "nested", "child.txt"), []byte("child"), 0600)
			invoke("upload_remote_directory", map[string]any{"localPath": folder, "remotePath": root + "/folder"})
			if text := invoke("read_remote_text", map[string]any{"path": root + "/folder/nested/child.txt"}).(remotefiles.Text); text.Content != "child" {
				t.Fatal("directory upload lost child")
			}
			invoke("list_remote_files", map[string]any{"path": root + "/folder/nested/empty"})
			// Cancel a live upload by the task ID delivered in its first event.
			cancelPath := filepath.Join(t.TempDir(), "cancel.bin")
			file, err := os.Create(cancelPath)
			if err != nil {
				t.Fatal(err)
			}
			file.Truncate(128 * 1024 * 1024)
			file.Close()
			previous := len(events)
			done := make(chan error, 1)
			go func() {
				_, err := s.transfers.Upload(context.Background(), "files", cancelPath, root+"/cancel.bin")
				done <- err
			}()
			deadline := time.Now().Add(3 * time.Second)
			var task string
			for task == "" && time.Now().Before(deadline) {
				mu.Lock()
				if len(events) > previous {
					task = events[previous].TaskID
				}
				mu.Unlock()
				if task == "" {
					time.Sleep(time.Millisecond)
				}
			}
			if task == "" {
				t.Fatal("transfer start event missing")
			}
			if err := s.transfers.Cancel(task); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("canceled transfer succeeded")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("transfer did not cancel promptly")
			}
			result, err := s.sessions.Execute(context.Background(), "files", sshclient.TerminalRole, "printf terminal-still-usable", false)
			if err != nil || !strings.Contains(result.Stdout, "terminal-still-usable") {
				t.Fatalf("transfer cancellation closed the terminal: %v, stdout=%q", err, result.Stdout)
			}
			history := invoke("list_transfer_history", nil).([]persistence.Row)
			if len(history) != 4 {
				t.Fatalf("missing transfer history: %d", len(history))
			}
			canceled := false
			for _, row := range history {
				if row["taskId"] == task {
					canceled = row["state"] == "canceled"
				}
			}
			if !canceled {
				t.Fatal("canceled final state was not persisted")
			}
			if fixture.name == "debian" {
				// Cancel after real download progress and preserve an existing local
				// destination; incomplete output belongs only in its temporary sibling.
				result, err := s.sessions.Execute(context.Background(), "files", sshclient.FileRole, "truncate -s 134217728 "+remotefiles.Quote(root+"/mid-download"), true)
				if err != nil || result.ExitStatus == nil || *result.ExitStatus != 0 {
					t.Fatal("cannot prepare download cancellation fixture")
				}
				local := filepath.Join(t.TempDir(), "existing.bin")
				os.WriteFile(local, []byte("keep original"), 0600)
				mu.Lock()
				previous = len(events)
				mu.Unlock()
				go func() {
					_, err := s.transfers.Download(context.Background(), "files", root+"/mid-download", local)
					done <- err
				}()
				task = ""
				deadline = time.Now().Add(3 * time.Second)
				for task == "" && time.Now().Before(deadline) {
					mu.Lock()
					for _, e := range events[previous:] {
						if e.State == "running" && e.Transferred > 0 && e.Transferred < e.Total {
							task = e.TaskID
							break
						}
					}
					mu.Unlock()
					if task == "" {
						time.Sleep(time.Millisecond)
					}
				}
				if task == "" {
					t.Fatal("download never reported live progress")
				}
				if err := s.transfers.Cancel(task); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-done:
					if err == nil {
						t.Fatal("canceled download succeeded")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("download cancellation blocked")
				}
				data, err := os.ReadFile(local)
				if err != nil || string(data) != "keep original" {
					t.Fatal("canceled download replaced the destination")
				}
				if files, err := os.ReadDir(filepath.Dir(local)); err != nil || len(files) != 1 {
					t.Fatal("partial download was not removed")
				}
			}
			invoke("delete_remote_path", map[string]any{"path": root + "/folder", "directory": true, "recursive": true})
		})
	}
}
