package uiwails

import (
	"net/http"
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/uiwails/dashboard"
)

// appGroupKeyLocked scopes local groups to the profile whose application list
// they describe. The public key survives renaming; the name is a fallback for
// profiles the manager has not resolved yet.
func (host *dashboardHost) appGroupKeyLocked() string {
	if host.profileID != "" {
		return host.profileID
	}
	return host.primaryName()
}

// appGroupsLocked returns the groups of the current profile.
func (host *dashboardHost) appGroupsLocked() []kaskad.AppGroup {
	key := host.appGroupKeyLocked()
	if key == "" {
		return nil
	}
	return host.settings.AppGroups[key]
}

// storeAppGroupsLocked writes the groups and persists the settings.
func (host *dashboardHost) storeAppGroupsLocked(groups []kaskad.AppGroup) error {
	key := host.appGroupKeyLocked()
	if key == "" {
		return nil
	}
	if host.settings.AppGroups == nil {
		host.settings.AppGroups = make(map[string][]kaskad.AppGroup)
	}
	previous, found := host.settings.AppGroups[key]
	host.settings.AppGroups[key] = dashboard.CopyGroups(groups)
	if err := host.settings.Save(); err != nil {
		if found {
			host.settings.AppGroups[key] = previous
		} else {
			delete(host.settings.AppGroups, key)
		}
		return err
	}
	return nil
}

// handleAppGroup serves the group editor and the group switch:
//
//	POST /api/apps/group {action:"save", name, newName, apps} -> State
//	POST /api/apps/group {action:"delete", name}               -> State
//	POST /api/apps/group {action:"toggle", name, enabled}      -> State
func (host *dashboardHost) handleAppGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action  string   `json:"action"`
		Name    string   `json:"name"`
		NewName string   `json:"newName"`
		Apps    []string `json:"apps"`
		Enabled bool     `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	if !host.canEditAppsLocked() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	groups := dashboard.CopyGroups(host.appGroupsLocked())
	host.appsErr = nil
	switch body.Action {
	case "save":
		draft := host.apps
		paths := make([]string, 0, len(body.Apps))
		for _, raw := range body.Apps {
			path := strings.TrimSpace(raw)
			if !dashboard.ValidAppPath(path) {
				host.appsErr = dashboard.ErrAppPath
				host.mu.Unlock()
				writeState(w, host)
				return
			}
			paths = append(paths, path)
			if slices.ContainsFunc(draft.Paths(), func(existing string) bool {
				return dashboard.AppKey(existing) == dashboard.AppKey(path)
			}) {
				continue
			}
			if err := draft.Add(path); err != nil {
				host.appsErr = err
				host.mu.Unlock()
				writeState(w, host)
				return
			}
		}
		updated, err := dashboard.SaveGroup(groups, body.Name, body.NewName, paths)
		if err != nil {
			host.appsErr = err
			break
		}
		if err := host.storeAppGroupsLocked(updated); err != nil {
			host.appsErr = err
			break
		}
		host.apps = draft
	case "delete":
		members := dashboard.GroupMembers(groups, body.Name)
		if err := host.storeAppGroupsLocked(dashboard.DeleteGroup(groups, body.Name)); err != nil {
			host.appsErr = err
			break
		}
		for _, path := range members {
			host.apps.RemovePath(path)
		}
	case "toggle":
		for _, path := range dashboard.GroupMembers(groups, body.Name) {
			host.apps.SetEnabled(path, body.Enabled)
		}
	}
	host.mu.Unlock()
	writeState(w, host)
}
