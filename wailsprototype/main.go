// Command wailsprototype is a throwaway shell for evaluating the Wails v3 UI.
// It renders the dashboard from JSON served by an in-process backend. The data
// is synthetic until the window is wired to the manager and the panel.
//go:build windows

package main

import (
	"embed"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"deepskaskad/windows/wailsprototype/state"
)

//go:embed frontend
var assets embed.FS

func main() {
	root, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	static := http.FileServer(http.FS(root))

	logPath := filepath.Join(os.Getenv("USERPROFILE"), "Desktop", "wails-prototype.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		logPath = filepath.Join(os.TempDir(), "wails-prototype.log")
		logFile, _ = os.Create(logPath)
	}
	logger := slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var app *application.App
	backend := state.New(func() {
		if app != nil {
			app.Quit()
		}
	})
	api := backend.Routes()

	app = application.New(application.Options{
		Name:        "DEEPS KASKAD",
		Description: "DEEPS KASKAD VPN client",
		Logger:      logger,
		LogLevel:    slog.LevelDebug,
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
					api.ServeHTTP(w, r)
					return
				}
				static.ServeHTTP(w, r)
			}),
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: false,
		},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "DEEPS KASKAD",
		Width:            980,
		Height:           700,
		MinWidth:         780,
		MinHeight:        520,
		InitialPosition:  application.WindowCentered,
		BackgroundColour: application.NewRGB(0x24, 0x24, 0x24),
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
