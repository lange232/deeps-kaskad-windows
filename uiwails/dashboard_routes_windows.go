//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
)

func (host *dashboardHost) handleRouteSplit(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		host.routes.ToggleSplit()
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleRoutePreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.ID == "" {
		invalidRequest(w)
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		selected := slices.Contains(host.routes.Draft.Presets, body.ID)
		if selected != body.Enabled {
			host.routes.TogglePreset(body.ID)
		}
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleRouteCustomToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		host.routes.ToggleCustom(body.Index)
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

// RouteSelectionInput is the transactional editor payload: the whole selection
// is replaced in one request, so closing the dialog without applying leaves no
// pending edits behind.
type RouteSelectionInput struct {
	Split   bool               `json:"split"`
	Presets []string           `json:"presets"`
	Custom  []RouteCustomInput `json:"custom"`
	Apply   bool               `json:"apply"`
	Restart bool               `json:"restart"`
}

// RouteCustomInput is one custom route group in the editor payload.
type RouteCustomInput struct {
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Prefixes  string `json:"prefixes"`
	Disabled  bool   `json:"disabled"`
	ShareApps bool   `json:"shareApps"`
}

func (host *dashboardHost) handleRouteSelection(w http.ResponseWriter, r *http.Request) {
	var body RouteSelectionInput
	if !decodeBody(w, r, &body) {
		return
	}

	var custom []kaskad.NamedRoute
	for _, input := range body.Custom {
		route, err := dashboard.BuildCustomRoute(dashboard.CustomRouteInput{
			Name:      input.Name,
			Icon:      input.Icon,
			Prefixes:  input.Prefixes,
			Disabled:  input.Disabled,
			ShareApps: input.ShareApps,
		})
		if err != nil {
			writeProblem(w, err, http.StatusBadRequest)
			return
		}
		custom = append(custom, route)
	}

	host.mu.Lock()
	if !host.routes.Loaded() {
		host.mu.Unlock()
		http.Error(w, ktext("The route list is no longer available.", "Список маршрутов больше недоступен."), http.StatusConflict)
		return
	}
	// The checkbox list selects what is visible on the main screen, not what
	// is routed. Preserve each visible preset's switch state from the draft.
	selection := host.routes.Draft.WithVisiblePresets(body.Presets)
	selection.Split = body.Split
	selection.Custom = custom
	if !body.Apply {
		host.routes.Draft = dashboard.CopySelection(selection)
		host.routeErr = nil
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	result, err := host.startRouteApplyLocked(selection, body.Restart)
	switch {
	case errors.Is(err, errRouteReconnectCanceled):
		w.Header().Set("X-Kaskad-Cancel", "reconnect")
		http.Error(w, "canceled", http.StatusConflict)
		return
	case err != nil:
		writeProblem(w, err, http.StatusConflict)
		return
	}
	if result != nil {
		select {
		case err = <-result:
			if err != nil {
				writeProblem(w, err, http.StatusInternalServerError)
				return
			}
		case <-r.Context().Done():
			return
		}
	}
	writeState(w, host)
}

func (host *dashboardHost) handleRouteApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart bool `json:"restart"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	_, err := host.startRouteApplyLocked(host.routes.Draft, body.Restart)
	if err != nil && !errors.Is(err, errRouteReconnectCanceled) {
		host.mu.Lock()
		host.routeErr = err
		host.mu.Unlock()
	}
	writeState(w, host)
}

var errRouteReconnectCanceled = errors.New("route reconnect canceled")

// startRouteApplyLocked always releases the mutex. The list can return as soon
// as the job starts; the editor waits on the buffered result for this job.
func (host *dashboardHost) startRouteApplyLocked(selection kaskad.RouteSelection, restart bool) (<-chan error, error) {
	if host.busy != "" || host.client == nil || !host.panelMode() || host.local == nil || host.profile == nil ||
		host.own.ID <= 0 || host.primaryKey() == "" || !host.routes.Loaded() {
		host.mu.Unlock()
		return nil, errors.New(ktext("Routes cannot be applied right now. Try again.",
			"Сейчас маршруты нельзя применить. Повторите попытку."))
	}
	if !host.isAdmin {
		host.routeErr = errAdminRequired
		host.mu.Unlock()
		return nil, errAdminRequired
	}

	selection = dashboard.CopySelection(selection)
	client, own := host.client, host.own
	tunnel, key := host.local, host.primaryKey()
	reconnectPending := host.routeReconnectPending
	if dashboard.SameSelection(host.routes.Saved, selection) {
		host.routes.Draft = selection
		if reconnectPending {
			host.busy = opRoutes
			host.mu.Unlock()
			result := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := resumeRouteTunnel(ctx, tunnel, key)
				host.mu.Lock()
				host.busy = ""
				if host.identityLocked(client, own.ID, key) {
					host.routeReconnectPending = err != nil
					host.routeErr = err
				} else {
					err = manager.ErrProfileIdentity
				}
				host.mu.Unlock()
				host.refreshLocal()
				result <- err
			}()
			return result, nil
		}
		host.routeErr = nil
		host.mu.Unlock()
		return nil, nil
	}
	presets := slices.Clone(host.catalog.Presets)
	settings := host.settings
	started := host.localState == manager.TunnelStarted
	reconnect := started || reconnectPending
	if started && !restart {
		host.busy = opRoutes
		host.mu.Unlock()
		confirmed := host.confirmReconnect()
		host.mu.Lock()
		if !confirmed || !host.identityLocked(client, own.ID, key) || host.local == nil || !host.routes.Loaded() {
			host.busy = ""
			host.mu.Unlock()
			if !confirmed {
				return nil, errRouteReconnectCanceled
			}
			return nil, manager.ErrProfileIdentity
		}
		started = host.localState == manager.TunnelStarted
	}
	host.routes.Draft = dashboard.CopySelection(selection)
	host.busy, host.routeErr = opRoutes, nil
	host.mu.Unlock()

	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		current, err := tunnel.StoredConfig()
		if err != nil {
			host.failRoutes(err)
			result <- err
			return
		}
		profile := profileFromConfig(current)
		panelSubnets := current.SharedSubnets
		if selection.Split {
			requestCtx, cancelSubnets := context.WithTimeout(ctx, 7*time.Second)
			rows, panelErr := client.Subnets(requestCtx, own.ID)
			cancelSubnets()
			if panelErr == nil {
				if prefixes, prefixErr := kaskad.SubnetPrefixes(rows); prefixErr == nil {
					panelSubnets = prefixes
				}
			}
		}
		storedOriginal := []string(nil)
		if settings.RouteConfigID == own.ID {
			storedOriginal = settings.RouteOriginalIP
		}
		plan, err := dashboard.PlanRoutes(dashboard.RoutePlanInput{
			Profile:        *profile,
			Selection:      selection,
			Presets:        presets,
			StoredOriginal: storedOriginal,
			PanelSubnets:   panelSubnets,
			Gateway:        own.Gateway,
		})
		if err != nil {
			host.failRoutes(err)
			result <- err
			return
		}

		saved, restarted, applyErr := tunnel.ApplyRoutes(key, plan.Routes, plan.LocalShared, started)
		var reconnectErr error
		switch {
		case restarted:
			reconnectErr = waitForTunnelStart(ctx, tunnel)
		case saved && reconnect && applyErr == nil:
			reconnectErr = resumeRouteTunnel(ctx, tunnel, key)
		case saved && reconnect:
			reconnectErr = applyErr
		}
		if applyErr == nil {
			applyErr = reconnectErr
		}
		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(client, own.ID, key) {
			host.routeErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			result <- manager.ErrProfileIdentity
			return
		}
		if saved {
			host.routeReconnectPending = reconnectErr != nil
			updated := host.settings
			updated.RouteConfigID = own.ID
			updated.RouteSelection = selection
			updated.SubnetRouteConfigID, updated.SubnetManagedRoutes = own.ID, plan.SubnetOwned
			updated.PendingSubnetRoutes = nil
			updated.RouteOriginalIP = plan.OriginalRoutes
			if err := updated.Save(); err != nil {
				applyErr = errors.Join(applyErr, err)
			} else {
				host.settings = updated
				host.routes.Draft = dashboard.CopySelection(selection)
				host.routes.Commit()
			}
		}
		host.routeErr = applyErr
		host.mu.Unlock()

		host.refreshLocal()
		host.requestPanelRefresh()
		result <- applyErr
	}()
	return result, nil
}

// resumeRouteTunnel resumes an interrupted reconnect without rewriting routes.
func resumeRouteTunnel(ctx context.Context, tunnel *manager.Tunnel, key string) error {
	state, err := tunnel.State()
	if err != nil {
		return err
	}
	if state == manager.TunnelStopped {
		if err := tunnel.SetRunningForKey(key, true); err != nil {
			return err
		}
	}
	return waitForTunnelStart(ctx, tunnel)
}

func (host *dashboardHost) failRoutes(err error) {
	host.mu.Lock()
	host.busy = ""
	host.routeErr = err
	host.mu.Unlock()
}

// handleRouteIcon serves a panel preset icon from the shared cache. The native
// interface downloads and rasterizes the same artwork through
// Client.PresetIconPath.
func (host *dashboardHost) handleRouteIcon(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	id := r.URL.Query().Get("id")
	host.mu.Lock()
	client := host.client
	scope := host.readContextLocked()
	presets := slices.Clone(host.catalog.Presets)
	host.mu.Unlock()
	if client == nil || id == "" {
		http.NotFound(w, r)
		return
	}
	var preset *kaskad.RoutePreset
	for index := range presets {
		if presets[index].ID == id {
			copy := presets[index]
			preset = &copy
			break
		}
	}
	if preset == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := requestReadContext(scope, r.Context(), 10*time.Second)
	defer cancel()
	file, err := client.PresetIconPath(ctx, *preset)
	if err != nil || file == "" || scope.Err() != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, file)
}
