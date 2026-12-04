package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func smokeEditor(app *application.App, host *desktopHost, reportPath string) error {
	raw := json.RawMessage(`{"sessionId":"smoke-no-session","path":"/smoke.txt","name":"smoke.txt","serverName":"UI smoke"}`)
	value, _, err := host.invoke(context.Background(), "open_editor_window", raw)
	if err != nil {
		return err
	}
	window, ok := app.Window.GetByName(value.(string))
	if !ok {
		return fmt.Errorf("editor window missing")
	}
	window.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		report, _ := json.MarshalIndent(map[string]any{"ready": true, "runtime": "wails", "backend": "go", "editorWindow": true, "editorReadErrorAndClose": true, "at": time.Now().UTC().Format(time.RFC3339)}, "", "  ")
		if err := os.WriteFile(reportPath, report, 0600); err != nil {
			app.Logger.Error("smoke report failed", "error", err)
		}
		app.Quit()
	})
	window.ExecJS(`(() => { const started = Date.now(); const timer = setInterval(() => {
if (document.querySelector('.editor-window-error')) { clearInterval(timer); document.querySelector('.editor-window-close').click(); }
else if (Date.now() - started > 15000) { clearInterval(timer); }
}, 50); })();`)
	return nil
}
