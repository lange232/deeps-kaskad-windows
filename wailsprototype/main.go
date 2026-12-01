// Command wailsprototype is a throwaway shell for evaluating the Wails v3 UI.
// It shows the dashboard layout with static data and does not talk to the
// manager or the panel yet.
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
)

//go:embed frontend
var assets embed.FS

func main() {
	root, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	logPath := filepath.Join(os.Getenv("USERPROFILE"), "Desktop", "wails-prototype.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		logPath = filepath.Join(os.TempDir(), "wails-prototype.log")
		logFile, _ = os.Create(logPath)
	}
	logger := slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: slog.LevelDebug}))
	app := application.New(application.Options{
		Name:        "DEEPS KASKAD",
		Logger:      logger,
		LogLevel:    slog.LevelDebug,
		Description: "DEEPS KASKAD VPN client",
		Assets: application.AssetOptions{
			Handler: http.FileServer(http.FS(root)),
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: false,
		},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "DEEPS KASKAD",
		// Keep the first window inside a 1024x768 desktop with its frame.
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
