package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"funshell/internal/desktop"
	"funshell/internal/remotefiles"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Native file dialogs and editor windows stay in the host; file IO and secrets
// remain in backend services. WindowKey scopes actions to the calling webview.
type desktopHost struct {
	app           *application.App
	main          *application.WebviewWindow
	mu            sync.Mutex
	approvedClose sync.Map
}

func (h *desktopHost) caller(ctx context.Context) application.Window {
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		return window
	}
	return h.main
}
func (h *desktopHost) bindDrops() {
	h.main.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		target := event.Context().DropTargetDetails()
		if target == nil {
			return
		}
		h.main.EmitEvent("funshell-files-dropped", map[string]any{"paths": event.Context().DroppedFiles(), "targetId": target.ElementID})
	})
}
func (h *desktopHost) invoke(ctx context.Context, command string, raw json.RawMessage) (any, bool, error) {
	switch command {
	case "reveal_local_file":
		var input struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, true, errors.New("本地路径无效")
		}
		return nil, true, desktop.RevealFile(input.Path)
	case "choose_upload_files":
		paths, err := h.app.Dialog.OpenFile().AttachToWindow(h.caller(ctx)).SetTitle("选择上传文件").CanChooseFiles(true).CanChooseDirectories(false).PromptForMultipleSelection()
		return paths, true, err
	case "choose_download_path":
		var input struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &input) != nil {
			return nil, true, errors.New("文件名无效")
		}
		if input.Name == "" || strings.ContainsAny(input.Name, `\/:*?"<>|`) {
			return nil, true, errors.New("文件名无法用于 Windows 本地路径")
		}
		path, err := h.app.Dialog.SaveFile().AttachToWindow(h.caller(ctx)).SetFilename(input.Name).CanCreateDirectories(true).PromptForSingleSelection()
		return path, true, err
	case "open_editor_window":
		var input struct {
			SessionID  string `json:"sessionId"`
			Path       string `json:"path"`
			Name       string `json:"name"`
			ServerName string `json:"serverName"`
		}
		if json.Unmarshal(raw, &input) != nil || input.SessionID == "" {
			return nil, true, errors.New("编辑窗口参数无效")
		}
		if err := remotefiles.ValidatePath(input.Path); err != nil {
			return nil, true, err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		key := sha256.Sum256([]byte(input.SessionID + "\x00" + input.Path))
		name := fmt.Sprintf("editor-%x", key[:16])
		if existing, ok := h.app.Window.GetByName(name); ok {
			existing.Show()
			existing.Focus()
			return name, true, nil
		}
		query := url.Values{"window": {"editor"}, "sessionId": {input.SessionID}, "path": {input.Path}, "serverName": {input.ServerName}}
		window := h.app.Window.NewWithOptions(application.WebviewWindowOptions{Name: name, Title: input.ServerName + " · " + input.Name + " · 文本编辑", URL: "/?" + query.Encode(), Width: 980, Height: 760, MinWidth: 560, MinHeight: 420, Windows: application.WindowsWindow{Theme: application.Light}})
		window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
			if _, allowed := h.approvedClose.LoadAndDelete(window.ID()); allowed {
				return
			}
			event.Cancel()
			window.EmitEvent("funshell-editor-close-requested", map[string]string{"sessionId": input.SessionID, "path": input.Path})
		})
		return name, true, nil
	case "close_editor_window":
		window := h.caller(ctx)
		if !strings.HasPrefix(window.Name(), "editor-") {
			return nil, true, errors.New("当前窗口不是编辑窗口")
		}
		h.approvedClose.Store(window.ID(), true)
		window.Close()
		return nil, true, nil
	}
	return nil, false, nil
}
