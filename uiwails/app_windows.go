//go:build windows

// Package uiwails hosts the Wails v3 user interface. It runs inside the UI
// process started by the manager and talks to it over the same manager IPC.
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
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"deepskaskad/windows/icon"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed assets
var assets embed.FS

// toggleTunnel starts or stops one named tunnel from the tray menu, using the
// same panel subnet refresh and identity check as the dashboard actions.
func (host *dashboardHost) toggleTunnel(ctx context.Context, name string) error {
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
		switch state {
		case manager.TunnelStarted:
			return host.runTunnelAction(ctx, &tunnels[i], "", false)
		case manager.TunnelStopped:
			key, err := tunnels[i].PublicKey()
			if err != nil {
				return err
			}
			return host.runTunnelAction(ctx, &tunnels[i], key, true)
		default:
			return manager.ErrTunnelChanging
		}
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

	logger, trayFailed, closeLog := newLogger()
	defer closeLog()

	holder := &windowHolder{}
	var (
		app      *application.App
		quitting atomic.Bool
		host     *dashboardHost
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
		// The handler runs on the raise thread; rebuilding may wait for
		// the screen list, so it goes to a goroutine.
		go func() {
			if _, ok := app.Window.GetByName("main"); !ok {
				if quitting.Load() {
					return
				}
				logger.Warn("activation received but the main window is gone; recreating")
				buildMainWindow(app, holder, logger, &quitting)
			}
			if window := holder.waitCurrent(10 * time.Second); window == nil {
				logger.Error("activation received but the main window did not appear")
				return
			}
			// Re-fetch by name: the holder pointer may have gone stale
			// while waiting, and raising a destroyed window is a silent
			// no-op.
			fresh, ok := app.Window.GetByName("main")
			if !ok {
				logger.Error("activation received but the main window is gone")
				return
			}
			window, ok := fresh.(*application.WebviewWindow)
			if !ok {
				logger.Error("activation received but the main window has an unexpected type")
				return
			}
			raiseApplicationWindow(app, window)
		}()
	}, logger)
	defer stopRaise()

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
			if host != nil {
				host.stopInstall()
			}
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	host = newDashboardHost(app, logger, isAdmin, requestQuit, holder.current)
	api.Store(host.handler())
	host.start(ctx)

	tray := newTrayController(app, holder, host, logger, requestQuit, &quitting, trayFailed)
	tray.start()
	defer tray.stop()

	go watchMainWindow(app, holder, logger, &quitting, ctx)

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
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			// Not every Windows registry maps the extension to a font type.
			w.Header().Set("Content-Type", "font/woff2")
		}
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

// watchMainWindow exits the process when the main window disappears. A
// windowless UI still holds the single-instance lock, so the only recovery
// is a fresh process, which the service starts after the exit.
func watchMainWindow(app *application.App, holder *windowHolder, logger *slog.Logger, quitting *atomic.Bool, ctx context.Context) {
	if holder.waitCurrent(30*time.Second) == nil {
		if ctx.Err() == nil && !quitting.Load() {
			logger.Error("main window was not created at startup; exiting")
			os.Exit(manager.UINoWindowExitCode)
		}
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if quitting.Load() {
			return
		}
		if _, ok := app.Window.GetByName("main"); ok {
			misses = 0
			continue
		}
		misses++
		logger.Warn("main window is missing", "consecutive", misses)
		if misses >= 3 {
			logger.Error("main window is gone; exiting so the service starts a fresh UI")
			os.Exit(manager.UINoWindowExitCode)
		}
	}
}

// trayAddWatcher sniffs the Wails warnings that report a notification icon
// the shell refused. Wails only re-adds icons that were registered before,
// so a failed first add needs an explicit retry driven by this signal.
type trayAddWatcher struct {
	inner  slog.Handler
	failed *atomic.Bool
}

func (w *trayAddWatcher) Enabled(ctx context.Context, level slog.Level) bool {
	return w.inner.Enabled(ctx, level)
}

func (w *trayAddWatcher) Handle(ctx context.Context, record slog.Record) error {
	message := record.Message
	if strings.Contains(message, "initial systray add failed") ||
		strings.Contains(message, "failed to re-add system tray icon") {
		w.failed.Store(true)
	}
	return w.inner.Handle(ctx, record)
}

func (w *trayAddWatcher) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &trayAddWatcher{inner: w.inner.WithAttrs(attrs), failed: w.failed}
}

func (w *trayAddWatcher) WithGroup(name string) slog.Handler {
	return &trayAddWatcher{inner: w.inner.WithGroup(name), failed: w.failed}
}
func newLogger() (*slog.Logger, *atomic.Bool, func()) {
	failed := &atomic.Bool{}
	path, file := openLogFile()
	if file == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil)), failed, func() {}
	}
	inner := slog.NewTextHandler(file, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(&trayAddWatcher{inner: inner, failed: failed})
	logger.Info("Wails interface starting",
		"version", version.Number, "pid", os.Getpid(), "log", path)
	return logger, failed, func() { _ = file.Close() }
}

func openLogFile() (string, *os.File) {
	directory := logDirectory()
	name := fmt.Sprintf("deeps-kaskad-wails-%s-%d.log", time.Now().Format("20060102-150405"), os.Getpid())
	path := filepath.Join(directory, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return path, nil
	}
	pruneLogFiles(directory)
	return path, file
}

// logDirectory keeps interface logs out of the %LOCALAPPDATA% root. Legacy
// per-run logs were written directly into %LOCALAPPDATA%; they are removed
// once so only the Logs subdirectory accumulates files.
func logDirectory() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return os.TempDir()
	}
	cleanupLegacyRootLogs(base)
	directory := filepath.Join(base, "DEEPS KASKAD", "Logs")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return os.TempDir()
	}
	return directory
}

func cleanupLegacyRootLogs(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !isRunLogFile(entry.Name()) {
			continue
		}
		_ = os.Remove(filepath.Join(base, entry.Name()))
	}
}

// isRunLogFile reports whether name is a per-run interface log created by
// openLogFile.
func isRunLogFile(name string) bool {
	if !strings.HasPrefix(name, "deeps-kaskad-wails-") || !strings.HasSuffix(name, ".log") {
		return false
	}
	return true
}

// pruneLogFiles keeps the newest keepRunLogs run logs, including the current
// one, and removes older ones.
func pruneLogFiles(directory string) {
	const keepRunLogs = 10
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	type runLog struct {
		name    string
		modTime time.Time
	}
	var logs []runLog
	for _, entry := range entries {
		if entry.IsDir() || !isRunLogFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		logs = append(logs, runLog{name: entry.Name(), modTime: info.ModTime()})
	}
	sort.Slice(logs, func(i, j int) bool {
		if logs[i].modTime.Equal(logs[j].modTime) {
			return logs[i].name > logs[j].name
		}
		return logs[i].modTime.After(logs[j].modTime)
	})
	for i, log := range logs {
		if i < keepRunLogs {
			continue
		}
		_ = os.Remove(filepath.Join(directory, log.name))
	}
}
