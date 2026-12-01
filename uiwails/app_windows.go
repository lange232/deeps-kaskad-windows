//go:build windows

// Package uiwails hosts the Wails v3 user interface. It runs inside the UI
// process started by the manager, so it uses the same manager IPC client as the
// native interface.
package uiwails

import (
	"embed"
	"encoding/json"
	"errors"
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

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/ui/icon"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed assets
var assets embed.FS

type tunnelView struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type stateView struct {
	Tunnels []tunnelView `json:"tunnels"`
	Primary string       `json:"primary"`
	Error   string       `json:"error,omitempty"`
}

func stateName(state manager.TunnelState) string {
	switch state {
	case manager.TunnelStarted:
		return "connected"
	case manager.TunnelStarting:
		return "connecting"
	case manager.TunnelStopping:
		return "disconnecting"
	case manager.TunnelStopped:
		return "disconnected"
	default:
		return "unknown"
	}
}

func collectState() stateView {
	var view stateView
	settings, err := kaskad.LoadSettings()
	if err == nil {
		view.Primary = settings.MainTunnelName
	}
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		view.Error = err.Error()
		return view
	}
	for i := range tunnels {
		state, err := tunnels[i].State()
		if err != nil {
			state = manager.TunnelUnknown
		}
		view.Tunnels = append(view.Tunnels, tunnelView{Name: tunnels[i].Name, State: stateName(state)})
	}
	return view
}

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
	return errors.New("tunnel not found")
}

func selectPrimary(name string) error {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return err
	}
	for i := range tunnels {
		if !strings.EqualFold(tunnels[i].Name, name) {
			continue
		}
		key, err := tunnels[i].PublicKey()
		if err != nil {
			return err
		}
		settings, err := kaskad.LoadSettings()
		if err != nil {
			return err
		}
		settings.MainTunnelSource = "local"
		settings.MainTunnelName, settings.MainTunnelKey = tunnels[i].Name, key
		return settings.Save()
	}
	return errors.New("tunnel not found")
}

func apiHandler(quit func()) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(collectState())
	})
	mux.HandleFunc("/api/toggle", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := toggleTunnel(body.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(collectState())
	})
	mux.HandleFunc("/api/primary", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := selectPrimary(body.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(collectState())
	})
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		go quit()
	})
	return mux
}

// Run starts the Wails application. It must be called on the UI goroutine after
// manager.InitializeIPCClient.
func Run() error {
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
		if window := holder.waitCurrent(3 * time.Second); window != nil {
			raiseWindow(window)
		}
	}, logger)
	defer stopRaise()

	app = application.New(application.Options{
		Name:        version.ProductName,
		Description: "DEEPS KASKAD VPN client",
		Icon:        icon.Product(),
		Logger:      logger,
		LogLevel:    slog.LevelInfo,
		Assets: application.AssetOptions{
			Handler: assetHandler(apiHandler(requestQuit)),
		},
		OnShutdown: func() {
			holder.saveGeometry()
		},
	})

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
// in-process manager client.
func assetHandler(api http.Handler) http.Handler {
	static, err := fs.Sub(assets, "assets")
	if err != nil {
		return api
	}
	files := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// newLogger writes one log file per UI process. Nothing secret is logged: the
// records describe window and tray events, never account data or tunnel
// configuration.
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
