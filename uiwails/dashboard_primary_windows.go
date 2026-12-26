//go:build windows

package uiwails

import (
	"net/http"
	"strings"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
)

func (host *dashboardHost) handlePrimary(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
		Name   string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	source := strings.ToLower(strings.TrimSpace(body.Source))
	if source != "local" && source != "panel" {
		invalidRequest(w)
		return
	}
	var key string
	if source == "local" && body.Name != "" {
		found := false
		if tunnels, err := manager.IPCClientTunnels(); err == nil {
			for index := range tunnels {
				if strings.EqualFold(tunnels[index].Name, body.Name) {
					public, err := tunnels[index].PublicKey()
					if err != nil || public == "" {
						break
					}
					found, key = true, public
					break
				}
			}
		}
		if !found {
			host.mu.Lock()
			host.problems = []dashboard.Problem{{
				Kind: dashboard.KindTunnel,
				Message: ktext("Could not read the selected tunnel's public key.",
					"Не удалось прочитать открытый ключ выбранного туннеля."),
			}}
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	if source == "panel" && host.client == nil {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindPanel,
			Message: ktext("Sign in with your panel account first.", "Сначала войдите с аккаунтом панели."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	settings := host.settings
	settings.MainTunnelSource = source
	if source == "local" {
		// The selector's "no tunnel" entry clears the saved local choice.
		settings.MainTunnelName, settings.MainTunnelKey = body.Name, key
	}
	if err := settings.Save(); err != nil {
		host.problems = []dashboard.Problem{localizeProblem(err)}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	previous := host.primarySelectionLocked()
	host.settings = settings
	host.problems = nil
	selected := host.primarySelectionLocked()
	if previous != selected {
		if previous.key == "" {
			previous.key = host.profileID
		}
		if host.local != nil && previous.key != "" {
			host.primaryViews[previous] = host.primaryView
		}
		host.primaryView = host.primaryViews[selected]
		delete(host.primaryViews, selected)
		if host.local != nil {
			host.localState = host.tunnelStates[strings.ToLower(host.local.Name)]
		}
		host.primaryRevision++
		host.primaryLoading = host.local == nil && (selected.name != "" || selected.key != "")
		host.subnetsPending = false
		host.subnetReconnectPending = false
		host.syncDraftsLocked(host.profileID)
	}
	host.syncPanelRouteLocked()
	host.mu.Unlock()

	go host.refreshLocal()
	host.requestPanelRefresh()
	writeState(w, host)
}
