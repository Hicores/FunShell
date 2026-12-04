package backend

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"

	"funshell/internal/filetransfer"
	"github.com/google/uuid"
)

func (s *Service) fileCommand(ctx context.Context, command string, a arguments) (any, error) {
	switch command {
	case "list_remote_files":
		return s.files.List(ctx, a.SessionID, a.Path)
	case "list_remote_identities":
		return s.files.Identities(ctx, a.SessionID)
	case "read_remote_text":
		return s.files.ReadText(ctx, a.SessionID, a.Path)
	case "write_remote_text":
		return nil, s.files.WriteText(ctx, a.SessionID, a.Path, a.Content)
	case "create_remote_file":
		return nil, s.files.Create(ctx, a.SessionID, a.Path, false)
	case "create_remote_directory":
		return nil, s.files.Create(ctx, a.SessionID, a.Path, true)
	case "rename_remote_path":
		return nil, s.files.Rename(ctx, a.SessionID, a.From, a.To)
	case "delete_remote_path":
		return nil, s.files.Delete(ctx, a.SessionID, a.Path, a.Directory, a.Recursive)
	case "chmod_remote_path":
		mode, err := decode[uint32](a.Mode)
		if err != nil {
			return nil, err
		}
		return nil, s.files.Chmod(ctx, a.SessionID, a.Path, mode, a.Recursive)
	case "chown_remote_path":
		return nil, s.files.Chown(ctx, a.SessionID, a.Path, a.Owner, a.Group, a.Recursive)
	case "create_remote_archive":
		return s.files.CreateArchive(ctx, a.SessionID, a.SourcePath, a.ArchivePath)
	case "extract_remote_archive":
		return s.files.ExtractArchive(ctx, a.SessionID, a.ArchivePath, a.DestinationPath)
	case "upload_remote_file":
		return s.transfers.Upload(ctx, a.SessionID, a.LocalPath, a.RemotePath)
	case "download_remote_file":
		return s.transfers.Download(ctx, a.SessionID, a.RemotePath, a.LocalPath)
	case "upload_remote_directory":
		return nil, s.transfers.UploadDirectory(ctx, a.SessionID, a.LocalPath, a.RemotePath, a.Confirmed)
	case "inspect_local_upload":
		return filetransfer.Inspect(ctx, a.LocalPath)
	case "cancel_file_transfer":
		return nil, s.transfers.Cancel(a.TaskID)
	case "open_remote_file":
		name := path.Base(a.RemotePath)
		// Remote POSIX names can contain characters which are path separators,
		// streams or reserved device names on the local Windows filesystem.
		if name == "." || name == "/" || strings.ContainsAny(name, `\/:*?"<>|`) {
			return nil, errors.New("远端文件名无法用于本地临时文件")
		}
		local := filepath.Join(s.paths.Temporary, uuid.NewString()+"-"+name)
		_, err := s.transfers.Download(ctx, a.SessionID, a.RemotePath, local)
		return local, err
	}
	return nil, errors.New("未知的文件命令")
}
