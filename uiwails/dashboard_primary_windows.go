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
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	host.selectionRequest++
	request := host.selectionRequest
	host.mu.Unlock()

	var key string
	if source == "local" && body.Name != "" {
		if tunnels, err := manager.IPCClientTunnels(); err == nil {
			for index := range tunnels {
				if strings.EqualFold(tunnels[index].Name, body.Name) {
					public, err := tunnels[index].PublicKey()
					if err != nil || public == "" {
						break
					}
					key = public
					break
				}
			}
		}
	}
	changed, err := host.selectPrimary(request, source, body.Name, key)
	if err != nil {
		writeProblem(w, err, http.StatusConflict)
		return
	}
	if changed {
		go host.refreshLocal()
		host.requestPanelRefresh()
	}
	writeState(w, host)
}

func (host *dashboardHost) selectPrimary(request uint64, source, name, key string) (bool, error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if request != host.selectionRequest {
		return false, nil
	}
	if host.busy != "" {
		return false, errOperationBusy()
	}
	if source == "local" && name != "" && key == "" {
		host.problems = []dashboard.Problem{{
			Kind: dashboard.KindTunnel,
			Message: ktext("Could not read the selected tunnel's public key.",
				"Не удалось прочитать открытый ключ выбранного туннеля."),
		}}
		return false, nil
	}
	if source == "panel" && host.client == nil {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindPanel,
			Message: ktext("Sign in with your panel account first.", "Сначала войдите с аккаунтом панели."),
		}}
		return false, nil
	}
	settings := host.settings
	settings.MainTunnelSource = source
	if source == "local" {
		// The selector's "no tunnel" entry clears the saved local choice.
		settings.MainTunnelName, settings.MainTunnelKey = name, key
	}
	if err := settings.Save(); err != nil {
		host.problems = []dashboard.Problem{localizeProblem(err)}
		return false, nil
	}
	previous := host.primarySelectionLocked()
	host.settings = settings
	host.problems = nil
	host.switchPrimaryLocked(previous, host.primarySelectionLocked())
	host.syncPanelRouteLocked()
	return true, nil
}

func (host *dashboardHost) switchPrimaryLocked(previous, selected primarySelection) {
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
		host.invalidateReadsLocked()
		host.primaryLoading = host.local == nil && (selected.name != "" || selected.key != "")
		host.subnetsPending = false
		host.subnetReconnectPending = false
		host.syncDraftsLocked(host.profileID)
	}
}
