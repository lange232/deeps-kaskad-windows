//go:build windows

// Package uiwails hosts the Wails v3 user interface. It runs inside the UI
// process started by the manager, so it uses the same manager IPC client as the
// native interface.
package uiwails

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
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

func apiHandler(currentApp func() *application.App) http.Handler {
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
		go func() {
			_, _ = manager.IPCClientQuit(false)
			if app := currentApp(); app != nil {
				app.Quit()
			}
		}()
	})
	return mux
}

// Run starts the Wails application. It must be called on the UI goroutine after
// manager.InitializeIPCClient.
func Run() error {
	static, err := fs.Sub(assets, "assets")
	if err != nil {
		return err
	}
	files := http.FileServer(http.FS(static))

	logPath := filepath.Join(os.Getenv("LOCALAPPDATA"), "deeps-kaskad-wails.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		logFile, _ = os.Create(filepath.Join(os.TempDir(), "deeps-kaskad-wails.log"))
	}
	logger := slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: slog.LevelInfo}))

	var app *application.App
	api := apiHandler(func() *application.App { return app })
	app = application.New(application.Options{
		Name:        "DEEPS KASKAD",
		Description: "DEEPS KASKAD VPN client",
		Logger:      logger,
		LogLevel:    slog.LevelDebug,
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					api.ServeHTTP(w, r)
					return
				}
				files.ServeHTTP(w, r)
			}),
		},
	})
	logger.Info("creating window")
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "DEEPS KASKAD",
		Width:            980,
		Height:           700,
		MinWidth:         780,
		MinHeight:        520,
		InitialPosition:  application.WindowCentered,
		BackgroundColour: application.NewRGB(0x24, 0x24, 0x24),
	})
	logger.Info("starting event loop")
	err = app.Run()
	logger.Error("event loop stopped", "error", err)
	return err
}
