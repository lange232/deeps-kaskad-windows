//go:build windows

package uiwails

import (
	"net/http"
	"slices"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	wgservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
)

// editApps serializes in-memory draft changes only. Dialogs, driver checks
// and service requests must run before entering the callback.
func (host *dashboardHost) editApps(edit func(*profileApps)) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.canEditAppsLocked() {
		edit(&host.profileApps)
	}
}

func (host *dashboardHost) handleAppToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.editApps(func(d *profileApps) {
		if slices.Contains(d.apps.Paths(), body.Path) {
			d.apps.SetEnabled(body.Path, body.Enabled)
			d.appsErr = nil
		}
	})
	writeState(w, host)
}

func (host *dashboardHost) handleAppRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.editApps(func(d *profileApps) {
		if index := slices.Index(d.apps.Paths(), body.Path); index >= 0 {
			d.apps.Remove(index)
			d.appsErr = nil
		}
	})
	writeState(w, host)
}

// handleAppMove reorders one application in the draft. Index is the final
// position after the source row is removed, like /api/exits/reorder: it is
// converted back to a gap before calling Move.
func (host *dashboardHost) handleAppMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Index int    `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.editApps(func(d *profileApps) {
		paths := d.apps.Paths()
		if body.Index < 0 || body.Index >= len(paths) {
			return
		}
		from := slices.IndexFunc(paths, func(path string) bool { return dashboard.AppKey(path) == dashboard.AppKey(body.Path) })
		if from >= 0 {
			gap := body.Index
			if gap > from {
				gap++
			}
			d.apps.Move(from, gap)
			d.appsErr = nil
		}
	})
	writeState(w, host)
}

func (host *dashboardHost) handleAppRouting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.editApps(func(d *profileApps) {
		if body.Enabled == d.apps.RoutingDisabled() {
			d.apps.ToggleRouting()
			d.appsErr = nil
		}
	})
	writeState(w, host)
}

func (host *dashboardHost) handleAppMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VPNOnly bool `json:"vpnOnly"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	available := !body.VPNOnly || vpnOnlyAvailable()
	host.editApps(func(d *profileApps) {
		if body.VPNOnly == d.apps.VPNOnly() {
			return
		}
		if !available {
			d.appsErr = wgservices.ErrorAppVPNDriver
			return
		}
		d.apps.ToggleVPNOnly()
		d.appsErr = nil
	})
	writeState(w, host)
}

// handleAppAdd opens the native file picker from Go, matching the native
// "Add apps…" flow.
func (host *dashboardHost) handleAppAdd(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	available := vpnOnlyAvailable()
	host.mu.Lock()
	if !host.canEditAppsLocked() || host.apps.VPNOnly() && !available {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	checkConflict := !host.apps.RoutingDisabled() && !host.apps.VPNOnly()
	key, scope := host.primaryKey(), host.readContextLocked()
	host.mu.Unlock()
	if checkConflict {
		if name := splitTunnelConflict(); name != "" {
			host.mu.Lock()
			if scope.Err() == nil && host.canEditAppsLocked() && !host.apps.RoutingDisabled() && !host.apps.VPNOnly() {
				host.problems = []dashboard.Problem{splitTunnelConflictProblem(name)}
			}
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}
	paths, err := host.pickExecutables(host.window())
	host.mu.Lock()
	if scope.Err() != nil || !host.canEditAppsLocked() || !host.identityLocked(nil, 0, key) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if err == nil {
		err = host.apps.AddPaths(paths)
	}
	if err != nil {
		host.appsErr = err
	} else if len(paths) > 0 {
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppEdit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	paths := host.apps.Paths()
	if !host.canEditAppsLocked() || body.Index < 0 || body.Index >= len(paths) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	key, oldPath := host.primaryKey(), paths[body.Index]
	scope := host.readContextLocked()
	host.mu.Unlock()
	path, err := host.pickExecutable()
	host.mu.Lock()
	paths = host.apps.Paths()
	if scope.Err() != nil || !host.canEditAppsLocked() || !host.identityLocked(nil, 0, key) || body.Index >= len(paths) || paths[body.Index] != oldPath {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if err == nil && path != "" {
		err = host.apps.Replace(body.Index, path)
	}
	if err != nil {
		host.appsErr = err
	} else if path != "" {
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppApply(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if !host.canEditAppsLocked() || !host.apps.Dirty() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	tunnel, key := host.local, host.primaryKey()
	apps, off := host.apps.Selection()
	vpnOnly := host.apps.VPNOnly()
	routingDisabled := host.apps.RoutingDisabled()
	host.busy, host.appsErr = opApps, nil
	host.mu.Unlock()

	go func() {
		_, err := tunnel.SetAppSelection(key, apps, off, vpnOnly, routingDisabled)

		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(nil, 0, key) {
			host.appsErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			return
		}
		if err != nil {
			host.appsErr = err
		} else {
			host.appsSaveRevision++
			host.apps.MarkSaved()
			host.appsErr = nil
		}
		host.mu.Unlock()

		if err == nil {
			host.refreshLocal()
		}
	}()
	writeState(w, host)
}

func (host *dashboardHost) canEditAppsLocked() bool {
	return host.busy == "" && host.profile != nil && host.local != nil && host.primaryKey() != "" && host.apps.Loaded() && host.isAdmin
}

// handleAppsFiles opens the native multi-select file picker and returns the
// chosen executables. Like the folder scan, it does not change the selection;
// the group editor adds the paths.
func (host *dashboardHost) handleAppsFiles(w http.ResponseWriter, _ *http.Request) {
	type entry struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	paths, err := host.pickExecutables(host.window())
	apps := make([]entry, 0, len(paths))
	if err == nil {
		for _, path := range paths {
			apps = append(apps, entry{Name: dashboard.AppName(path), Path: path})
		}
	}
	writeJSON(w, struct {
		Apps []entry `json:"apps"`
	}{Apps: apps})
}
