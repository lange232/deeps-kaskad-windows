//go:build windows

package uiwails

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

func showAbout(app *application.App) {
	const name = "about"
	application.InvokeSync(func() {
		if existing, ok := app.Window.GetByName(name); ok {
			window := existing.(*application.WebviewWindow)
			raiseWindow(window)
			window.EmitEvent("kaskad:about-shown")
			return
		}
		app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: name, Title: ktext("About DEEPS KASKAD", "О DEEPS KASKAD"), URL: "/about.html?language=" + ktext("en", "ru"),
			Width: 620, Height: 580, MinWidth: 480, MinHeight: 420,
			BackgroundColour: application.NewRGB(0x16, 0x16, 0x16),
			InitialPosition:  application.WindowCentered,
			Windows:          application.WindowsWindow{Theme: application.Dark},
		})
	})
}

func (host *dashboardHost) handleAboutOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	showAbout(host.app)
	w.WriteHeader(http.StatusNoContent)
}

// updateCheckCall is one in-flight GitHub request shared by the startup and
// manual checks.
type updateCheckCall struct {
	done   chan struct{}
	update version.Update
	err    error
}

// checkUpdate sends at most one request at a time. A caller that arrives while
// a request is in flight waits for that result instead of asking GitHub again.
func (host *dashboardHost) checkUpdate(ctx context.Context) (version.Update, error) {
	host.updateCheckMu.Lock()
	call := host.updateCheck
	leader := call == nil
	if leader {
		call = &updateCheckCall{done: make(chan struct{})}
		host.updateCheck = call
	}
	host.updateCheckMu.Unlock()

	if !leader {
		select {
		case <-call.done:
			return call.update, call.err
		case <-ctx.Done():
			return version.Update{}, ctx.Err()
		}
	}

	call.update, call.err = version.CheckUpdate(ctx)
	close(call.done)
	host.updateCheckMu.Lock()
	if host.updateCheck == call {
		host.updateCheck = nil
	}
	host.updateCheckMu.Unlock()
	return call.update, call.err
}

func (host *dashboardHost) checkStartupUpdate(ctx context.Context) {
	update, err := host.checkUpdate(ctx)
	if err != nil {
		if ctx.Err() == nil {
			host.logger.Warn("cannot check for updates at startup", "error", err)
		}
		return
	}
	host.mu.Lock()
	// A completed manual check takes precedence over the startup result.
	stored := host.update == nil
	if stored {
		host.update = &update
	}
	host.mu.Unlock()
	if !stored {
		return
	}
	// The About window may have been opened before this check finished, so
	// tell it to reload the now-cached result.
	if window, ok := host.app.Window.GetByName("about"); ok {
		if about, ok := window.(*application.WebviewWindow); ok {
			about.EmitEvent("kaskad:update-checked")
		}
	}
}

func (host *dashboardHost) handleAbout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	details := fmt.Sprintf(ktext("App version: %s\nWintun version: %s\nGo version: %s\nOperating system: %s\nArchitecture: %s",
		"Версия приложения: %s\nВерсия Wintun: %s\nВерсия Go: %s\nОперационная система: %s\nАрхитектура: %s"),
		version.Number, version.WintunVersion(), strings.TrimPrefix(runtime.Version(), "go"), version.OsName(), version.Arch())
	host.mu.Lock()
	update := host.update
	host.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, struct {
		Details string          `json:"details"`
		Update  *version.Update `json:"update,omitempty"`
	}{Details: details, Update: update})
}

func (host *dashboardHost) handleAboutUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	update, err := host.checkUpdate(r.Context())
	if err != nil {
		host.logger.Warn("cannot check for updates", "error", err)
		http.Error(w, ktext("Could not check for updates on GitHub.", "Не удалось проверить обновления на GitHub."),
			http.StatusBadGateway)
		return
	}
	host.mu.Lock()
	host.update = &update
	host.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, update)
}

func (host *dashboardHost) handleAboutRelease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag       string `json:"tag"`
		Installer bool   `json:"installer"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	target := version.UpdateURL(body.Tag, body.Installer)
	if target == "" {
		invalidRequest(w)
		return
	}
	if err := host.app.Browser.OpenURL(target); err != nil {
		host.logger.Warn("cannot open the release in the browser", "error", err)
		http.Error(w, ktext("Could not open GitHub in the browser.", "Не удалось открыть GitHub в браузере."),
			http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (host *dashboardHost) handleAboutInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag string `json:"tag"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if version.UpdateURL(body.Tag, true) == "" {
		invalidRequest(w)
		return
	}
	if !host.updateInstalling.CompareAndSwap(false, true) {
		http.Error(w, ktext("An update is already in progress.", "Обновление уже выполняется."), http.StatusConflict)
		return
	}
	started := false
	path := ""
	defer func() {
		if !started {
			if path != "" {
				os.Remove(path)
			}
			host.updateInstalling.Store(false)
		}
	}()

	systemDirectory, err := windows.GetSystemDirectory()
	if err != nil {
		http.Error(w, ktext("Windows Installer is unavailable.", "Установщик Windows недоступен."), http.StatusInternalServerError)
		return
	}
	path, err = version.DownloadInstaller(r.Context(), body.Tag)
	switch {
	case errors.Is(err, version.ErrReleaseChanged):
		http.Error(w, ktext("The latest release has changed. Check for updates again.",
			"Последний релиз изменился. Проверьте обновления заново."), http.StatusConflict)
		return
	case errors.Is(err, version.ErrNoVerifiedMSI):
		http.Error(w, ktext("GitHub does not provide a SHA-256 digest for this installer.",
			"GitHub не предоставил контрольную сумму SHA-256 для этого установщика."), http.StatusConflict)
		return
	case err != nil:
		host.logger.Warn("cannot download or verify update", "error", err)
		http.Error(w, ktext("Could not download or verify the MSI from GitHub.",
			"Не удалось скачать или проверить MSI с GitHub."), http.StatusBadGateway)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	command := exec.Command(filepath.Join(systemDirectory, "msiexec.exe"), "/i", path, "/norestart")
	command.Dir = systemDirectory
	if err := command.Start(); err != nil {
		host.logger.Warn("cannot start Windows Installer", "error", err)
		http.Error(w, ktext("Could not start Windows Installer.", "Не удалось запустить установщик Windows."),
			http.StatusInternalServerError)
		return
	}
	started = true
	go func() {
		if err := command.Wait(); err != nil {
			host.logger.Info("Windows Installer exited", "error", err)
		}
		os.Remove(path)
		host.updateInstalling.Store(false)
	}()
	w.WriteHeader(http.StatusNoContent)
}
