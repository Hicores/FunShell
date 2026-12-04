package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"funshell/internal/backend"
	"funshell/internal/desktop"
	"funshell/internal/portable"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:dist
var frontend embed.FS

// Bridge is deliberately the only object bound to JavaScript.
type Bridge struct {
	service      *backend.Service
	window       *application.WebviewWindow
	host         *desktopHost
	traceStartup bool
}

func (b *Bridge) Invoke(ctx context.Context, command string, args json.RawMessage) (any, error) {
	if b.traceStartup {
		b.host.app.Logger.Info("smoke IPC", "command", command)
	}
	if value, handled, err := b.host.invoke(ctx, command, args); handled {
		return value, err
	}
	if command == "set_window_theme" {
		var input struct {
			Theme string `json:"theme"`
		}
		if err := json.Unmarshal(args, &input); err != nil || (input.Theme != "light" && input.Theme != "dark") {
			return nil, fmt.Errorf("无效的窗口主题")
		}
		return nil, desktop.SetTheme(uintptr(b.host.caller(ctx).NativeWindow()), input.Theme == "dark")
	}
	return b.service.InvokeContext(ctx, command, args)
}

func (b *Bridge) ServiceShutdown() error { return b.service.ServiceShutdown() }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dataDirectory := flag.String("data-dir", "", "Optional explicit portable data directory (default: executable directory)")
	smokeReport := flag.String("smoke-ui", "", "Write a readiness report and exit after the real WebView/frontend/backend round trip")
	flag.Parse()
	var paths portable.Paths
	var err error
	if *dataDirectory == "" {
		paths, err = portable.Discover()
	} else {
		paths, err = portable.At(*dataDirectory)
	}
	if err != nil {
		return err
	}
	logfile, err := os.OpenFile(filepath.Join(paths.Logs, "funshell-go.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer logfile.Close()
	logger := slog.New(slog.NewTextHandler(logfile, nil))
	assets, err := fs.Sub(frontend, "dist")
	if err != nil {
		return err
	}
	var mainWindow *application.WebviewWindow
	instanceKey := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(paths.Root))))
	// Scope single-instance activation to the portable data directory so copies
	// and isolated acceptance runs never activate the user's running instance.
	app := application.New(application.Options{
		Name: "FunShell", Description: "Portable SSH server management workspace",
		Logger:  logger,
		Assets:  application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(paths.Temporary, "webview")},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: fmt.Sprintf("com.funshell.go.%x", instanceKey[:16]),
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if mainWindow != nil {
					mainWindow.Restore()
					mainWindow.Show()
					mainWindow.Focus()
					desktop.Activate(uintptr(mainWindow.NativeWindow()))
				}
			},
		},
	})
	service, err := backend.Open(paths, func(name string, data any) { app.Event.Emit(name, data) })
	if err != nil {
		return err
	}
	defer service.ServiceShutdown()
	mainWindow = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "FunShell", Width: 1440, Height: 900, MinWidth: 1000, MinHeight: 640,
		URL: "/", BackgroundColour: application.NewRGB(245, 247, 250),
		Windows:        application.WindowsWindow{Theme: application.Light},
		EnableFileDrop: true,
	})
	host := &desktopHost{app: app, main: mainWindow}
	host.bindDrops()
	app.RegisterService(application.NewService(&Bridge{service: service, window: mainWindow, host: host, traceStartup: *smokeReport != ""}))
	var ready atomic.Bool
	if *smokeReport != "" {
		mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { logger.Info("smoke native runtime ready") })
		app.Event.On("funshell-ready", func(*application.CustomEvent) {
			logger.Info("smoke frontend startup complete")
			if !ready.CompareAndSwap(false, true) {
				return
			}
			// Also verify a real secondary WebView and its window-scoped close IPC.
			// Synthetic session data deliberately exercises the editor's read-error UI.
			err := smokeEditor(app, host, *smokeReport)
			if err != nil {
				logger.Error("editor smoke failed", "error", err)
				ready.Store(false)
				app.Quit()
			}
		})
		go func() {
			select {
			case <-time.After(40 * time.Second):
				if _, err := os.Stat(*smokeReport); err != nil {
					logger.Error("frontend readiness timeout")
					app.Quit()
				}
			case <-app.Context().Done():
			}
		}()
	}
	if err := app.Run(); err != nil {
		return err
	}
	if *smokeReport != "" && !ready.Load() {
		return fmt.Errorf("Go UI readiness check failed; see %s", logfile.Name())
	}
	if *smokeReport != "" {
		if _, err := os.Stat(*smokeReport); err != nil {
			return fmt.Errorf("Go editor UI readiness check failed; see %s", logfile.Name())
		}
	}
	return nil
}
