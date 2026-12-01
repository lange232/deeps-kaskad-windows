//go:build windows

// Package uiwails hosts the Wails v3 user interface. It runs inside the UI
// process started by the manager, so it uses the same manager IPC client as the
// native interface.
package uiwails

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/ui/icon"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed assets
var assets embed.FS

// toggleTunnel starts or stops one named tunnel. It is shared by the tray menu
// and the dashboard's primary-tunnel action.
func toggleTunnel(name string) error {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return err
	}
	for i := range tunnels {
		if !strings.EqualFold(tunnels[i].Name, name) {
			continue
		}
		state, err := tunnels[i].State()
		if err != nil {
			return err
		}
		if state == manager.TunnelStarted {
			return tunnels[i].Stop()
		}
		return tunnels[i].Start()
	}
	return fmt.Errorf("tunnel %q not found", name)
}

// Run starts the Wails application. It must be called on the UI goroutine after
// manager.InitializeIPCClient.
func Run(isAdmin bool) error {
	instance, alreadyRunning, err := acquireInstance()
	if err != nil {
		return err
	}
	if alreadyRunning {
		// A UI process for this session already owns the mutex. Bring its
		// window up instead of opening a second one.
		raiseExistingInstance(5 * time.Second)
		return nil
	}
	defer instance.release()

	logger, closeLog := newLogger()
	defer closeLog()

	holder := &windowHolder{}
	var (
		app      *application.App
		quitting atomic.Bool
	)
	requestQuit := func() {
		if !quitting.CompareAndSwap(false, true) {
			return
		}
		logger.Info("quit requested")
		// Save before talking to the manager: the service kills its UI
		// processes as part of shutting down.
		holder.saveGeometry()
		if _, err := manager.IPCClientQuit(true); err != nil {
			logger.Warn("cannot stop the manager service", "error", err)
		}
		if app != nil {
			app.Quit()
		}
	}

	stopRaise := startRaiseServer(func() {
		if !webView2RuntimeInstalled() {
			// A second launch can arrive while this process waits; repeat the
			// explanation rather than raising a window that does not exist.
			reportMissingWebView2()
			return
		}
		if window := holder.waitCurrent(3 * time.Second); window != nil {
			raiseWindow(window)
		}
	}, logger)
	defer stopRaise()

	if !webView2RuntimeInstalled() {
		// Wails renders through WebView2 and cannot create its window without
		// it. Tell the user where to get the runtime and keep this UI process
		// alive: exiting here would make the manager relaunch it every second.
		// The wait also picks the runtime up as soon as it is installed.
		reportMissingWebView2()
		logger.Warn("Microsoft Edge WebView2 Runtime is missing; waiting for installation")
		for !webView2RuntimeInstalled() {
			time.Sleep(5 * time.Second)
		}
		logger.Info("Microsoft Edge WebView2 Runtime detected; starting the Wails interface")
	}

	var api atomic.Value // http.Handler, set once the dashboard host exists

	app = application.New(application.Options{
		Name:        version.ProductName,
		Description: "DEEPS KASKAD VPN client",
		Icon:        icon.Product(),
		Logger:      logger,
		LogLevel:    slog.LevelInfo,
		Assets: application.AssetOptions{
			Handler: assetHandler(&api),
		},
		OnShutdown: func() {
			holder.saveGeometry()
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	host := newDashboardHost(app, logger, isAdmin, requestQuit, holder.current)
	api.Store(host.handler())
	host.start(ctx)

	tray := newTrayController(app, holder, logger, requestQuit)
	tray.start()
	defer tray.stop()

	managerStopping := manager.IPCClientRegisterManagerStopping(func() {
		// The service is going away, so there is nothing left to stop; just
		// leave the event loop.
		if quitting.CompareAndSwap(false, true) && app != nil {
			logger.Info("manager service stopped")
			app.Quit()
		}
	})
	defer managerStopping.Unregister()

	createWindow(app, holder, logger, &quitting)

	logger.Info("starting the Wails event loop")
	err = app.Run()
	logger.Info("the Wails event loop stopped", "error", err)
	return err
}

// assetHandler serves the embedded frontend and routes API calls to the
// dashboard handler once it is registered.
func assetHandler(api *atomic.Value) http.Handler {
	static, err := fs.Sub(assets, "assets")
	if err != nil {
		return http.NotFoundHandler()
	}
	files := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			handler, _ := api.Load().(http.Handler)
			if handler == nil {
				http.Error(w, ktext("The dashboard is starting.", "Панель управления запускается."), http.StatusServiceUnavailable)
				return
			}
			handler.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// newLogger writes one log file per UI process. Nothing secret is logged: the
// records describe window, tray and dashboard events, never account data,
// tokens or tunnel configuration.
func newLogger() (*slog.Logger, func()) {
	path, file := openLogFile()
	if file == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil)), func() {}
	}
	logger := slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: slog.LevelInfo}))
	logger.Info("Wails interface starting",
		"version", version.Number, "pid", os.Getpid(), "log", path)
	return logger, func() { _ = file.Close() }
}

func openLogFile() (string, *os.File) {
	directory := os.Getenv("LOCALAPPDATA")
	if directory == "" {
		directory = os.TempDir()
	}
	name := fmt.Sprintf("deeps-kaskad-wails-%s-%d.log", time.Now().Format("20060102-150405"), os.Getpid())
	path := filepath.Join(directory, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		return path, file
	}
	path = filepath.Join(os.TempDir(), name)
	file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return path, nil
	}
	return path, file
}
