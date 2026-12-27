//go:build windows

package uiwails

import (
	"strings"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
	"deepskaskad/windows/version"
)

func stateToken(state manager.TunnelState) string {
	switch state {
	case manager.TunnelStarted:
		return "connected"
	case manager.TunnelStarting:
		return "connecting"
	case manager.TunnelStopping:
		return "disconnecting"
	case manager.TunnelStopped:
		return "disconnected"
	default:
		return "unknown"
	}
}

func (host *dashboardHost) language() string {
	if kRussian() {
		return "ru"
	}
	return "en"
}

// snapshot builds the JSON document served by every endpoint.
func (host *dashboardHost) snapshot() dashboard.State {
	host.refreshDriverStatus()
	available := vpnOnlyAvailable()
	host.mu.Lock()
	defer host.mu.Unlock()
	host.revision++
	return host.buildStateLocked(available)
}

// buildStateLocked only projects the current model. No service or disk reads.
func (host *dashboardHost) buildStateLocked(vpnAvailable bool) dashboard.State {
	state := dashboard.State{
		Revision:      host.revision,
		Language:      host.language(),
		Version:       version.Number,
		SignedIn:      host.client != nil,
		Email:         host.settings.Email,
		Server:        host.settings.Server,
		ExpiresAt:     host.settings.ExpiresAt,
		IsAdmin:       host.isAdmin,
		Busy:          host.busy,
		Problems:      append([]dashboard.Problem(nil), host.problems...),
		TunnelTraffic: host.tunnelTraffic,
	}
	if host.update != nil {
		state.UpdateTag = host.update.Tag
	}
	if host.client != nil {
		state.PanelVersion = host.account.Panel.Version
		state.PanelRoute = "public"
		if host.client.UsingTunnel() {
			state.PanelRoute = "tunnel"
		}
	}
	if host.panelMode() {
		state.Mode = "panel"
	} else {
		state.Mode = "local"
	}

	primary := dashboard.Primary{
		Selected:   host.primaryName(),
		ProfileKey: host.primaryKey(),
		Source:     state.Mode,
		Available:  host.local != nil,
		Loading:    host.primaryLoading,
		Enabled:    state.Mode != "panel" || host.own.Enabled,
		State:      stateToken(host.localState),
		Handshake:  host.own.Handshake,
	}
	if primary.ProfileKey == "" {
		primary.ProfileKey = host.profileID
	}
	if host.local != nil {
		primary.Name = host.local.Name
		primary.Failed = host.tunnelFailures[strings.ToLower(primary.Name)]
	}
	if host.local == nil {
		switch {
		case primary.Loading:
		case primary.Selected == "":
			primary.Note = ktext("Choose a local tunnel to connect.",
				"Выберите локальный туннель для подключения.")
		case state.Mode == "panel":
			primary.Note = ktext("This PC is not set up on the panel yet.",
				"Этот ПК ещё не настроен на панели.")
		default:
			primary.Note = ktext("The selected tunnel is unavailable. Choose another.",
				"Выбранный туннель недоступен. Выберите другой.")
		}
	} else if state.Mode == "panel" && host.own.ID > 0 && !host.own.Enabled {
		primary.Note = ktext("The profile is disabled on the server.",
			"Профиль отключён на сервере.")
	} else if !host.isAdmin {
		primary.Note = ktext("An administrator must change profiles and routing.",
			"Профили и маршрутизацию должен менять администратор.")
	}
	state.Primary = primary

	for _, tunnel := range host.tunnels {
		name := strings.ToLower(tunnel.Name)
		entry := dashboard.Tunnel{
			Name:    tunnel.Name,
			State:   stateToken(host.tunnelStates[name]),
			Failed:  host.tunnelFailures[name],
			Own:     host.settings.OwnTunnelName != "" && strings.EqualFold(tunnel.Name, host.settings.OwnTunnelName),
			Primary: strings.EqualFold(tunnel.Name, primary.Name),
		}
		state.Tunnels = append(state.Tunnels, entry)
	}

	panelAvailable := host.client != nil && host.own.ID > 0 && host.panelMode()
	canEdit := host.busy == ""

	state.Exits.Section = dashboard.Section{
		Available: panelAvailable,
		Loaded:    host.exitsLoaded,
		Editable:  panelAvailable && host.exitsLoaded && canEdit,
		Dirty:     host.exits.Dirty(),
		CanApply:  panelAvailable && host.exitsLoaded && host.exits.Dirty() && canEdit,
		Error:     problemOrNil(host.exitsErr),
	}
	state.Exits.Rows = dashboard.BuildExits(host.exits, host.localState == manager.TunnelStarted)

	subnetsAvailable := panelAvailable && host.local != nil && host.primaryKey() != ""
	subnetsDirty := host.subnetApplyPendingLocked()
	state.Subnets.Section = dashboard.Section{
		Available: subnetsAvailable,
		Loaded:    host.subnetsLoaded,
		Editable:  subnetsAvailable && host.subnetsLoaded && host.isAdmin && canEdit,
		Dirty:     subnetsDirty,
		CanApply:  subnetsAvailable && host.subnetsLoaded && host.profile != nil && host.isAdmin && subnetsDirty && canEdit,
		Error:     problemOrNil(host.subnetsErr),
	}
	state.Subnets.Rows = dashboard.BuildSubnets(host.subnets)

	routesAvailable := panelAvailable && host.local != nil && host.primaryKey() != ""
	routesDirty := host.routes.Dirty() || host.routeReconnectPending
	state.Routes.Section = dashboard.Section{
		Available: routesAvailable,
		Loaded:    host.routes.Loaded(),
		Editable:  routesAvailable && host.routes.Loaded() && host.isAdmin && canEdit,
		Dirty:     routesDirty,
		CanApply:  routesAvailable && host.isAdmin && routesDirty && canEdit,
		Error:     problemOrNil(host.routeErr),
	}
	rows, catalog := dashboard.BuildRoutes(host.routes.Draft, host.catalog.Presets)
	state.Routes.Full = !host.routes.Draft.Split
	state.Routes.Rows = rows
	catalog.Loaded = catalog.Loaded || len(host.catalog.Presets) > 0
	catalog.Stale = host.catalog.Stale
	state.Routes.Catalog = catalog
	if host.catalogErr != nil && state.Routes.Error == nil {
		state.Routes.Error = problemOrNil(host.catalogErr)
	}

	singlePeer := host.profile != nil && host.profile.SinglePeer
	state.Apps.Section = dashboard.Section{
		Available: host.profile != nil,
		Loaded:    host.apps.Loaded(),
		Editable:  singlePeer && host.apps.Loaded() && host.isAdmin && canEdit,
		Dirty:     host.apps.Dirty(),
		CanApply:  singlePeer && host.isAdmin && host.apps.Dirty() && canEdit,
		Error:     problemOrNil(host.appsErr),
	}
	if host.profile != nil && !host.profile.SinglePeer && state.Apps.Section.Error == nil {
		state.Apps.Section.Error = &dashboard.Problem{
			Kind: dashboard.KindInvalid,
			Message: ktext("Application routing needs a profile with one peer and automatic routes.",
				"Для маршрутизации приложений нужен профиль с одним peer и автоматическими маршрутами."),
		}
	}
	state.Apps.RoutingEnabled = host.apps.Loaded() && !host.apps.RoutingDisabled()
	state.Apps.VPNOnly = host.apps.VPNOnly()
	state.Apps.CanApplyLive = host.localState == manager.TunnelStarted && host.apps.CanApplyLive()
	state.Apps.VPNOnlyAvailable = vpnAvailable
	state.Apps.CanAdd = host.profile != nil && host.apps.Loaded() && host.isAdmin && canEdit &&
		len(host.apps.Paths()) < dashboard.MaxApps
	groups := host.appGroupsLocked()
	state.Apps.Rows = dashboard.BuildApps(host.apps, groups)
	state.Apps.Groups = dashboard.GroupNames(groups)

	if host.storageErr != nil {
		state.Problems = append(state.Problems, dashboard.Problem{
			Kind:    dashboard.KindStorage,
			Message: ktext("Could not open the secure settings.", "Не удалось открыть защищённые настройки."),
		})
	}
	if host.panelErr != nil && state.Exits.Error == nil {
		state.Exits.Error = problemOrNil(host.panelErr)
	}
	if panelAvailable && host.exitsLoaded {
		state.Primary.ExitSummary = dashboard.ExitLabel(host.exits.Rows)
	}

	state.Advanced = dashboard.Advanced{
		Notice: host.advancedNotice,
		Driver: host.driverStatus,
	}
	if host.advancedDetails != nil {
		details := *host.advancedDetails
		details.State, details.Failed = primary.State, primary.Failed
		details.CanConnect = host.localState == manager.TunnelStarted || host.localState == manager.TunnelStopped
		if host.localState != manager.TunnelStarted {
			details.Handshake, details.Traffic, details.RxBytes, details.TxBytes = "", "", 0, 0
		}
		state.Advanced.Details = &details
	}
	return state
}

// identityLocked reports whether the primary tunnel is still the one an
// operation started with. Names and keys are compared instead of pointers
// because the polling loop rebuilds the tunnel values.
func (host *dashboardHost) identityLocked(client *kaskad.Client, ownID int, key string) bool {
	if key != "" && host.primaryKey() != key {
		return false
	}
	if client != nil && host.client != client {
		return false
	}
	if ownID != 0 && host.own.ID != ownID {
		return false
	}
	return true
}

func (host *dashboardHost) setAdvancedNotice(kind, message string) {
	host.mu.Lock()
	host.advancedNotice = &dashboard.Message{Kind: kind, Message: message}
	host.mu.Unlock()
}

// setProblem replaces the dashboard-level problem banner.
func (host *dashboardHost) setProblem(problem dashboard.Problem) {
	host.mu.Lock()
	host.problems = []dashboard.Problem{problem}
	host.mu.Unlock()
}
