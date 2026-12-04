//go:build windows

package uiwails

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"deepskaskad/windows/appscan"
	"golang.org/x/sys/windows"
)

// appIndex caches the installed-application scan: resolving Start Menu
// shortcuts on every dialog open would be slow and pointless.
type appIndex struct {
	mu      sync.Mutex
	apps    []appscan.App
	scanned time.Time
}

func (index *appIndex) list() []appscan.App {
	index.mu.Lock()
	defer index.mu.Unlock()
	if !index.scanned.IsZero() && time.Since(index.scanned) < 10*time.Minute {
		return index.apps
	}
	index.apps = appscan.StartMenu()
	if len(index.apps) == 0 {
		// A system without readable Start Menu shortcuts still gets a list;
		// browsing for a file remains available either way.
		index.apps = appscan.Scan(appRoots())
	}
	index.scanned = time.Now()
	return index.apps
}

func appRoots() []string {
	var roots []string
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_ProgramFiles,
		windows.FOLDERID_ProgramFilesX86,
	} {
		if path, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT); err == nil {
			roots = append(roots, path)
		}
	}
	if local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT); err == nil {
		roots = append(roots, filepath.Join(local, "Programs"))
	}
	return roots
}

func (host *dashboardHost) handleAppsInstalled(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, struct {
		Apps []appscan.App `json:"apps"`
	}{Apps: host.index.list()})
}

// handleAppsFolder asks for one folder and returns the executables below it.
// The dialog does not change the selection; the group editor adds the chosen
// paths afterwards.
func (host *dashboardHost) handleAppsFolder(w http.ResponseWriter, _ *http.Request) {
	dialog := host.app.Dialog.OpenFile()
	dialog.SetTitle(ktext("Choose a folder", "Выберите папку"))
	dialog.CanChooseFiles(false)
	dialog.CanChooseDirectories(true)
	if window := host.window(); window != nil {
		dialog.AttachToWindow(window)
	}
	response := struct {
		Folder string        `json:"folder"`
		Apps   []appscan.App `json:"apps"`
	}{}
	folder, err := dialog.PromptForSingleSelection()
	if err == nil && strings.TrimSpace(folder) != "" {
		response.Folder = folder
		response.Apps = appscan.ScanFolder(folder)
	}
	writeJSON(w, response)
}

func (host *dashboardHost) handleAppIcon(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.NotFound(w, r)
		return
	}
	size := int32(32)
	switch r.URL.Query().Get("size") {
	case "16":
		size = 16
	case "48":
		size = 48
	}
	host.mu.Lock()
	allowed := slices.Contains(host.apps.Paths(), path)
	host.mu.Unlock()
	if !allowed {
		for _, app := range host.index.list() {
			if app.Path == path {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		http.NotFound(w, r)
		return
	}
	data := appIconPNG(path, size)
	if len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=3600")
	_, _ = w.Write(data)
}

func (host *dashboardHost) handleAppsAddPaths(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paths []string `json:"paths"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.profile == nil || !host.isAdmin || host.apps.VPNOnly() && !vpnOnlyAvailable() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	var err error
	for _, path := range body.Paths {
		if addErr := host.apps.Add(path); addErr != nil {
			err = addErr
			break
		}
	}
	if err != nil {
		host.appsErr = err
	} else if len(body.Paths) > 0 {
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
