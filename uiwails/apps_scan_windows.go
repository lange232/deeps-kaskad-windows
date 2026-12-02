//go:build windows

package uiwails

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"deepskaskad/windows/appscan"
	"golang.org/x/sys/windows"
)

// appIndex caches the installed-application scan: walking Program Files on
// every dialog open would be slow and pointless.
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
	index.apps = appscan.Scan(appRoots())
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
