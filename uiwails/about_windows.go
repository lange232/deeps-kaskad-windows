//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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

func (host *dashboardHost) checkUpdate(ctx context.Context) (version.Update, error) {
	return host.updateChecks.do(ctx, version.CheckUpdate)
}

func (host *dashboardHost) checkStartupUpdate(ctx context.Context) {
	var update version.Update
	var err error
	// The network may not be ready right after logon (no DNS yet); retry a
	// couple of times before giving up for this session.
	for attempt := 0; ; attempt++ {
		update, err = host.checkUpdate(ctx)
		if err == nil || ctx.Err() != nil || attempt >= 2 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(45 * time.Second):
		}
	}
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
	host.mu.Lock()
	update := host.update
	host.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, struct {
		Version string          `json:"version"`
		Wintun  string          `json:"wintun"`
		Go      string          `json:"go"`
		OS      string          `json:"os"`
		Arch    string          `json:"arch"`
		Update  *version.Update `json:"update,omitempty"`
	}{
		Version: version.Number,
		Wintun:  version.WintunVersion(),
		Go:      strings.TrimPrefix(runtime.Version(), "go"),
		OS:      version.OsName(),
		Arch:    version.Arch(),
		Update:  update,
	})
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

// installPhase describes a background MSI download for the About window.
const (
	installIdle        = "idle"
	installDownloading = "downloading"
	installReady       = "ready"
	installFailed      = "failed"
)

// installJob tracks one background MSI download. The host owns the job;
// temp files of failed or replaced downloads are removed by the download
// itself, files of replaced successful downloads by the replacing call.
type installJob struct {
	tag    string
	path   string
	done   int64
	total  int64
	phase  string
	errKey string // release-changed, no-digest or download; localized on read
	cancel context.CancelFunc
}

// installErrKey maps a download failure to a message identifier.
func installErrKey(err error) string {
	switch {
	case errors.Is(err, version.ErrReleaseChanged):
		return "release-changed"
	case errors.Is(err, version.ErrNoVerifiedMSI):
		return "no-digest"
	default:
		return "download"
	}
}

func installErrText(key string) string {
	switch key {
	case "release-changed":
		return ktext("The latest release has changed. Check for updates again.",
			"Последний релиз изменился. Проверьте обновления заново.")
	case "no-digest":
		return ktext("GitHub does not provide a SHA-256 digest for this installer.",
			"GitHub не предоставил контрольную сумму SHA-256 для этого установщика.")
	default:
		return ktext("Could not download or verify the MSI from GitHub.",
			"Не удалось скачать или проверить MSI с GitHub.")
	}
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
	host.installMu.Lock()
	defer host.installMu.Unlock()
	if host.installerBusy.Load() {
		http.Error(w, ktext("An update is already in progress.", "Обновление уже выполняется."), http.StatusConflict)
		return
	}
	if job := host.installJob; job != nil {
		switch {
		case job.phase == installDownloading:
			http.Error(w, ktext("An update is already in progress.", "Обновление уже выполняется."), http.StatusConflict)
			return
		case job.phase == installReady && job.tag == body.Tag:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			host.stopInstallLocked()
		}
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	job := &installJob{tag: body.Tag, phase: installDownloading, cancel: cancel}
	host.installJob = job
	go host.downloadInstall(job, ctx)
	w.WriteHeader(http.StatusNoContent)
}

// downloadInstall fetches and verifies the MSI in the background so the
// About window stays responsive and shows progress. Closing the window does
// not cancel it; POST /api/about/install/cancel does.
func (host *dashboardHost) downloadInstall(job *installJob, ctx context.Context) {
	path, err := version.DownloadInstallerProgress(ctx, job.tag, func(done, total int64) {
		host.installMu.Lock()
		if host.installJob == job {
			job.done, job.total = done, total
		}
		host.installMu.Unlock()
	})
	host.installMu.Lock()
	defer host.installMu.Unlock()
	if host.installJob != job {
		// Cancelled and replaced while finishing: drop an accidentally
		// completed file so it does not linger in the temp directory.
		if err == nil {
			os.Remove(path)
		}
		return
	}
	if err != nil {
		if ctx.Err() != nil {
			host.installJob = nil
			return
		}
		host.logger.Warn("cannot download or verify update", "error", err)
		job.phase, job.errKey = installFailed, installErrKey(err)
		return
	}
	job.phase, job.path = installReady, path
}

// stopInstallLocked aborts the background download, if any, and drops its
// state. The caller must hold installMu.
func (host *dashboardHost) stopInstallLocked() {
	if host.installJob == nil {
		return
	}
	host.installJob.cancel()
	// The failing download removes its own temporary file; a ready one is
	// removed here because nothing else owns it anymore.
	if host.installJob.phase == installReady {
		os.Remove(host.installJob.path)
	}
	host.installJob = nil
}

// stopInstall aborts the background download, if any.
func (host *dashboardHost) stopInstall() {
	host.installMu.Lock()
	defer host.installMu.Unlock()
	host.stopInstallLocked()
}

func (host *dashboardHost) handleAboutInstallState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	host.installMu.Lock()
	defer host.installMu.Unlock()
	state := struct {
		Phase      string `json:"phase"`
		Tag        string `json:"tag,omitempty"`
		Downloaded int64  `json:"downloaded,omitempty"`
		Total      int64  `json:"total,omitempty"`
		Error      string `json:"error,omitempty"`
	}{Phase: installIdle}
	if job := host.installJob; job != nil {
		state.Phase, state.Tag = job.phase, job.tag
		state.Downloaded, state.Total = job.done, job.total
		if job.phase == installFailed {
			state.Error = installErrText(job.errKey)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, state)
}

func (host *dashboardHost) handleAboutInstallCancel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag string `json:"tag"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.installMu.Lock()
	defer host.installMu.Unlock()
	if job := host.installJob; job != nil && (body.Tag == "" || job.tag == body.Tag) {
		host.stopInstallLocked()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (host *dashboardHost) handleAboutInstallRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag string `json:"tag"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.installMu.Lock()
	if host.installerBusy.Load() {
		host.installMu.Unlock()
		http.Error(w, ktext("An update is already in progress.", "Обновление уже выполняется."), http.StatusConflict)
		return
	}
	job := host.installJob
	if job == nil || job.phase != installReady || job.tag != body.Tag {
		host.installMu.Unlock()
		invalidRequest(w)
		return
	}
	path := job.path
	host.installJob = nil
	host.installerBusy.Store(true)
	host.installMu.Unlock()

	systemDirectory, err := windows.GetSystemDirectory()
	if err != nil {
		host.installerBusy.Store(false)
		os.Remove(path)
		http.Error(w, ktext("Windows Installer is unavailable.", "Установщик Windows недоступен."), http.StatusInternalServerError)
		return
	}
	command := exec.Command(filepath.Join(systemDirectory, "msiexec.exe"), "/i", path, "/norestart")
	command.Dir = systemDirectory
	if err := command.Start(); err != nil {
		host.installerBusy.Store(false)
		os.Remove(path)
		host.logger.Warn("cannot start Windows Installer", "error", err)
		http.Error(w, ktext("Could not start Windows Installer.", "Не удалось запустить установщик Windows."),
			http.StatusInternalServerError)
		return
	}
	go func() {
		if err := command.Wait(); err != nil {
			host.logger.Info("Windows Installer exited", "error", err)
		}
		os.Remove(path)
		host.installerBusy.Store(false)
	}()
	w.WriteHeader(http.StatusNoContent)
}
