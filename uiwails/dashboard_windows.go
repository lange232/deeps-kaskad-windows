//go:build windows

package uiwails

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
	"deepskaskad/windows/version"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	wgservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/ivpnsplit"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows/registry"
)

// errAdminRequired marks edits that need the elevated client.
var errAdminRequired = errors.New("administrator access is required")

// dashboardHost owns the dashboard state. HTTP handlers only read a snapshot
// and start operations; every blocking manager or panel call runs on a
// goroutine so the webview stays responsive while the service works.
type dashboardHost struct {
	app           *application.App
	logger        *slog.Logger
	isAdmin       bool
	quit          func()
	window        func() *application.WebviewWindow
	installerBusy atomic.Bool

	// installJob is the background MSI download, if any. It is guarded by
	// installMu; the installer running state lives in installerBusy.
	installMu  sync.Mutex
	installJob *installJob

	updateChecks updateCheckGroup

	mu                sync.Mutex
	revision          uint64
	index             appIndex
	devicesErr        error
	devicesRefreshErr error
	update            *version.Update

	// Persisted session and the latest account snapshot.
	settings        kaskad.Settings
	storageErr      error
	client          *kaskad.Client
	account         kaskad.Account
	accountRevision uint64
	own             kaskad.Config

	// Local profiles and the resolved primary tunnel.
	tunnels             []manager.Tunnel
	tunnelStates        map[string]manager.TunnelState
	tunnelFailures      map[string]bool
	tunnelStatesChecked time.Time
	tunnelKeys          map[string]string
	tunnelKeysRevision  uint64
	tunnelTraffic       map[string]dashboard.TunnelTraffic
	trafficChecked      time.Time
	primaryView
	primaryViews    map[primarySelection]primaryView
	primaryRevision uint64
	primaryLoading  bool

	// Advanced page.
	advancedNotice       *dashboard.Message
	driverDisablePending bool
	driverStatus         dashboard.DriverStatus
	driverChecked        time.Time

	// Panel data. panelBusy guards the refresh goroutine; panelErr keeps the
	// last failure visible without discarding the last known rows.
	panelBusy      bool
	panelErr       error
	panelRefreshed time.Time
	// panelRouteUp remembers whether the panel's in-tunnel address was used on
	// the previous snapshot, so a reconnect clears the previous failure.
	panelRouteUp bool

	exits             kaskad.ExitDraft
	exitsLoaded       bool
	exitsErr          error
	exitOrderRevision uint64

	subnets        kaskad.SubnetDraft
	subnetsLoaded  bool
	subnetsErr     error
	subnetsPending bool
	subnetRevision uint64

	catalog        kaskad.PresetCatalog
	catalogETag    string
	catalogErr     error
	catalogFetched time.Time

	appsSaveRevision uint64

	// busy names the operation in flight; problems are dashboard-level
	// failures such as connect or primary selection.
	busy     string
	problems []dashboard.Problem
}

// primaryView keeps the last resolved data and uncommitted changes together.
// Inactive views are kept in memory and aren't refreshed.
type primaryView struct {
	local                 *manager.Tunnel
	localState            manager.TunnelState
	profile               *dashboard.Profile
	profileID             string
	advancedDetails       *dashboard.TunnelDetails
	routes                dashboard.RouteDraft
	routeErr              error
	routeReconnectPending bool
	apps                  dashboard.AppsDraft
	appsErr               error
}

type primarySelection struct {
	name, key string
	panel     bool
	configID  int
}

func newDashboardHost(app *application.App, logger *slog.Logger, isAdmin bool, quit func(), window func() *application.WebviewWindow) *dashboardHost {
	return &dashboardHost{
		app:            app,
		logger:         logger,
		isAdmin:        isAdmin,
		quit:           quit,
		window:         window,
		tunnelKeys:     make(map[string]string),
		tunnelStates:   make(map[string]manager.TunnelState),
		tunnelFailures: make(map[string]bool),
		primaryViews:   make(map[primarySelection]primaryView),
	}
}

// start loads the saved session and keeps the snapshot fresh.
func (host *dashboardHost) start(ctx context.Context) {
	go host.checkStartupUpdate(ctx)
	go func() {
		host.loadSettings()
		host.refreshLocal()
		host.requestPanelRefresh()

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				host.refreshLocal()
				host.mu.Lock()
				// Refresh exits/subnets more often while connected, where the
				// current-exit marker and latency matter.
				limit := 60 * time.Second
				if host.localState == manager.TunnelStarted {
					limit = 15 * time.Second
				}
				stale := host.client != nil && !host.panelBusy && host.busy == "" &&
					time.Since(host.panelRefreshed) > limit
				host.mu.Unlock()
				if stale {
					host.requestPanelRefresh()
				}
			}
		}
	}()
}

func (host *dashboardHost) loadSettings() {
	settings, err := kaskad.LoadSettings()
	host.mu.Lock()
	defer host.mu.Unlock()
	host.settings, host.storageErr = settings, err
	host.client = nil
	if err == nil && settings.Token != "" && settings.ExpiresAt > time.Now().Unix() {
		client, clientErr := kaskad.New(settings.Server, settings.Token)
		if clientErr == nil {
			host.client = client
		}
	}
	if err == nil {
		host.own = settings.OwnConfig
		host.catalog, host.catalogETag = loadCachedCatalog(settings)
		host.primaryLoading = host.primaryName() != "" || host.primaryKey() != ""
	}
}

// loadCachedCatalog restores the preset catalogue cached for this account.
func loadCachedCatalog(settings kaskad.Settings) (kaskad.PresetCatalog, string) {
	var legacySelected []string
	if settings.RouteConfigID > 0 && settings.RouteConfigID == settings.OwnConfig.ID {
		legacySelected = settings.RouteSelection.ConfiguredPresets()
	}
	catalog, etag, _ := kaskad.LoadCachedCatalog(settings.Server, settings.Email, legacySelected)
	return catalog, etag
}

// panelMode mirrors the native rule: an explicit local choice wins, otherwise
// a signed-in session selects the panel profile.
func (host *dashboardHost) panelMode() bool {
	switch host.settings.MainTunnelSource {
	case "panel":
		return true
	case "local":
		return false
	default:
		return host.client != nil
	}
}

func (host *dashboardHost) primaryName() string {
	if host.panelMode() {
		return host.settings.OwnTunnelName
	}
	return host.settings.MainTunnelName
}

func (host *dashboardHost) primaryKey() string {
	if host.panelMode() {
		return host.settings.OwnTunnelKey
	}
	return host.settings.MainTunnelKey
}

func (host *dashboardHost) primarySelectionLocked() primarySelection {
	selection := primarySelection{
		name: strings.ToLower(host.primaryName()), key: host.primaryKey(), panel: host.panelMode(),
	}
	if selection.panel {
		selection.configID = host.settings.OwnConfig.ID
	}
	return selection
}

// recordTunnelChange keeps service failures scoped to the affected tunnel.
// Notifications can arrive while a local refresh is reading older states.
func (host *dashboardHost) recordTunnelChange(name string, state manager.TunnelState, err error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.tunnelStatesChecked = time.Now()
	key := strings.ToLower(name)
	host.tunnelStates[key] = state
	if err != nil {
		host.tunnelFailures[key] = true
	} else {
		delete(host.tunnelFailures, key)
	}
	if host.local != nil && strings.EqualFold(host.local.Name, name) {
		host.localState = state
		if state == manager.TunnelStarted && err == nil && host.routeReconnectPending {
			host.routeReconnectPending = false
			if !host.routes.Dirty() {
				host.routeErr = nil
			}
		}
	}
}

// refreshLocal resolves the configured primary profile, its state and the
// editable parts of its configuration, and reads counters for running tunnels.
// It never touches the panel.
func (host *dashboardHost) refreshLocal() {
	host.mu.Lock()
	settings := host.settings
	panel := host.panelMode()
	primaryRevision := host.primaryRevision
	appsSaveRevision := host.appsSaveRevision
	storageErr := host.storageErr
	host.mu.Unlock()
	if storageErr != nil {
		return
	}

	refreshStarted := time.Now()
	tunnels, listErr := manager.IPCClientTunnels()
	if listErr != nil {
		return
	}
	keys := host.knownKeys(tunnels)

	name, key := settings.MainTunnelName, settings.MainTunnelKey
	if panel {
		name, key = settings.OwnTunnelName, settings.OwnTunnelKey
	}
	local := findTunnel(tunnels, keys, name, key)
	samples, _ := manager.IPCClientTunnelTraffic()
	states := make(map[string]manager.TunnelState, len(tunnels))
	traffic := make(map[string]dashboard.TunnelTraffic)
	for index := range tunnels {
		tunnel := &tunnels[index]
		name := strings.ToLower(tunnel.Name)
		value, err := tunnel.State()
		if err != nil {
			value = manager.TunnelUnknown
		}
		states[name] = value
		if value != manager.TunnelStarted {
			continue
		}
		entry := dashboard.TunnelTraffic{ProfileKey: keys[tunnel.Name]}
		if sample, ok := samples[tunnel.Name]; ok {
			entry.ProfileKey = sample.ProfileKey
			entry.Sample = &dashboard.TrafficSample{
				At: sample.At, RxBytes: sample.RxBytes, TxBytes: sample.TxBytes,
			}
		}
		traffic[name] = entry
	}

	state := manager.TunnelUnknown
	var profile *dashboard.Profile
	var profileKey string
	var details *dashboard.TunnelDetails
	if local != nil {
		state = states[strings.ToLower(local.Name)]
		if stored, err := local.StoredConfig(); err == nil {
			profile = profileFromConfig(stored)
			if storedKey := stored.Interface.PrivateKey.Public().String(); key == "" || storedKey == key {
				profileKey = storedKey
			} else {
				// The profile no longer matches the saved identity: editing
				// it would change a panel-issued key.
				profile = nil
			}
			sample := samples[local.Name]
			if state != manager.TunnelStarted || profileKey != "" && sample.ProfileKey != profileKey {
				sample = manager.TunnelTrafficSample{}
			}
			details = tunnelDetails(local.Name, stored, sample, settings, host.isAdmin)
		}
	}

	host.mu.Lock()
	defer host.mu.Unlock()
	if !refreshStarted.After(host.tunnelStatesChecked) {
		return
	}
	// Counter reads are independent of selection. A slower overlapping
	// refresh must not replace a more recent set of running tunnels.
	if refreshStarted.After(host.trafficChecked) {
		host.tunnelTraffic = traffic
		host.trafficChecked = refreshStarted
	}
	// Discard the result when the selection changed while it was being read.
	if host.settings.MainTunnelSource != settings.MainTunnelSource ||
		host.settings.MainTunnelName != settings.MainTunnelName ||
		host.settings.MainTunnelKey != settings.MainTunnelKey ||
		host.settings.OwnTunnelName != settings.OwnTunnelName ||
		host.settings.OwnTunnelKey != settings.OwnTunnelKey ||
		host.panelMode() != panel || host.primaryRevision != primaryRevision || host.appsSaveRevision != appsSaveRevision {
		return
	}
	host.tunnels = tunnels
	host.tunnelStates = states
	host.tunnelStatesChecked = refreshStarted
	for name := range host.tunnelFailures {
		if state, exists := states[name]; !exists || state == manager.TunnelStarted || state == manager.TunnelStarting {
			delete(host.tunnelFailures, name)
		}
	}
	host.primaryLoading = false
	host.local, host.localState = local, state
	host.advancedDetails = details
	if panel && local != nil && (host.settings.OwnTunnelName != local.Name || profileKey != "" && host.settings.OwnTunnelKey != profileKey) {
		host.settings.OwnTunnelName = local.Name
		if profileKey != "" {
			host.settings.OwnTunnelKey = profileKey
		}
		if err := host.settings.Save(); err != nil {
			host.logger.Debug("cannot save the resolved tunnel name", "error", err)
		}
	}
	if profile == nil {
		host.profile = nil
		host.profileID = ""
		return
	}
	host.profile = profile
	host.profileID = profileKey
	host.syncDraftsLocked(profileKey)
}

// knownKeys caches public keys for the tunnels that currently exist. The cache
// is invalidated after every profile change, and names that disappeared are
// dropped on each refresh.
func (host *dashboardHost) knownKeys(tunnels []manager.Tunnel) map[string]string {
	host.mu.Lock()
	revision := host.tunnelKeysRevision
	cached := host.tunnelKeys
	keys := make(map[string]string, len(tunnels))
	var missing []manager.Tunnel
	for _, tunnel := range tunnels {
		if key := cached[tunnel.Name]; key != "" {
			keys[tunnel.Name] = key
		} else {
			missing = append(missing, tunnel)
		}
	}
	host.mu.Unlock()

	for _, tunnel := range missing {
		if key, err := tunnel.PublicKey(); err == nil && key != "" {
			keys[tunnel.Name] = key
		}
	}

	host.mu.Lock()
	if host.tunnelKeysRevision == revision {
		host.tunnelKeys = keys
	}
	host.mu.Unlock()
	return keys
}

func (host *dashboardHost) invalidateTunnelKeysLocked() {
	host.tunnelKeys = make(map[string]string)
	host.tunnelKeysRevision++
}

// invalidateTunnelKeys makes the next local refresh re-read public keys, e.g.
// after a profile was created, renamed, replaced or deleted.
func (host *dashboardHost) invalidateTunnelKeys() {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.invalidateTunnelKeysLocked()
}

func tunnelExists(tunnels []manager.Tunnel, name string) bool {
	for index := range tunnels {
		if strings.EqualFold(tunnels[index].Name, name) {
			return true
		}
	}
	return false
}

func findTunnel(tunnels []manager.Tunnel, keys map[string]string, name, key string) *manager.Tunnel {
	if key != "" {
		// Prefer the remembered name among profiles that share a key.
		for index := range tunnels {
			if keys[tunnels[index].Name] == key && strings.EqualFold(tunnels[index].Name, name) {
				return &tunnels[index]
			}
		}
		for index := range tunnels {
			if keys[tunnels[index].Name] == key {
				return &tunnels[index]
			}
		}
	}
	if name != "" {
		for index := range tunnels {
			if strings.EqualFold(tunnels[index].Name, name) {
				if key == "" || keys[tunnels[index].Name] == key {
					return &tunnels[index]
				}
			}
		}
	}
	return nil
}

// syncDraftsLocked brings the drafts in line with a freshly read profile.
// Pending edits are kept unless the profile identity itself changed.
func (host *dashboardHost) syncDraftsLocked(profileKey string) {
	profile := host.profile
	if profile == nil {
		return
	}
	expectedKey := host.primaryKey()
	identityChanged := profileKey != "" && expectedKey != "" && profileKey != expectedKey
	ownID := host.settings.OwnConfig.ID

	if host.settings.OwnConfig.ID > 0 {
		host.own = host.settings.OwnConfig
	}

	appsDirty := host.apps.Dirty()
	if !appsDirty || identityChanged {
		host.apps.Reset(*profile)
	}
	if identityChanged {
		host.appsErr = nil
	}

	baseline := kaskad.RouteSelection{Split: profile.Split()}
	if ownID > 0 && host.settings.RouteConfigID == ownID {
		baseline = host.settings.RouteSelection
	}
	if !host.routes.Loaded() || identityChanged || !dashboard.SameSelection(host.routes.Saved, baseline) {
		host.routes.Reset(baseline)
		host.routeErr = nil
	}
	host.subnetsPending = host.subnetsNeedSyncLocked(profile)
}

// subnetsNeedSyncLocked reports whether the profile's routes differ from what
// the loaded panel subnets require. Route lists compare by canonical set, so
// config order, masking and whitespace cannot fake a pending sync.
func (host *dashboardHost) subnetsNeedSyncLocked(profile *dashboard.Profile) bool {
	if !host.subnetsLoaded || profile == nil || !profile.SinglePeer {
		return false
	}
	desired, err := kaskad.SubnetPrefixes(host.subnets.Rows)
	if err != nil {
		return false
	}
	// handleSubnetApply stores the panel proxy alongside the subnets, so the
	// sync check must expect it too; otherwise Apply can never clear pending.
	proxy := host.own.ProxyPrefix(profile.Addresses)
	desired, err = sharedSubnetsWithProxy(desired, proxy, host.logger.Warn)
	if err != nil {
		return false
	}
	expected, _, routeErr := kaskad.ReconcileSubnetRoutes(profile.AllowedRoutes(), nil, nil, desired)
	if routeErr != nil {
		return false
	}
	currentRoutes, ok := dashboard.CanonicalRoutes(profile.AllowedRoutes())
	if !ok {
		return false
	}
	expectedRoutes, ok := dashboard.CanonicalRoutes(expected)
	if !ok {
		return false
	}
	current, sharedErr := conf.NormalizeSharedSubnets(profile.SharedSubnets)
	if sharedErr != nil {
		return true
	}
	return !slices.Equal(currentRoutes, expectedRoutes) || !slices.Equal(current, desired)
}

func profileFromConfig(config conf.Config) *dashboard.Profile {
	profile := &dashboard.Profile{
		SinglePeer:         len(config.Peers) == 1,
		SharedSubnets:      slices.Clone(config.SharedSubnets),
		DisabledApps:       slices.Clone(config.DisabledApps),
		AppRoutingDisabled: config.AppRoutingDisabled,
	}
	for _, address := range config.Interface.Addresses {
		profile.Addresses = append(profile.Addresses, address.IP.String())
	}
	for _, server := range config.Interface.DNS {
		profile.DNS = append(profile.DNS, server.String())
	}
	if len(config.Peers) == 1 {
		for _, prefix := range config.Peers[0].AllowedIPs {
			profile.AllowedIPs = append(profile.AllowedIPs, prefix.String())
		}
	}
	profile.Apps, profile.VPNOnly = config.AppSelection()
	return profile
}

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
	host.mu.Lock()
	defer host.mu.Unlock()
	host.syncPanelRouteLocked()

	host.revision++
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
		if host.client.TunnelError() != nil {
			message := ktext("The panel's in-tunnel address is unavailable; the public address is used instead.",
				"Внутренний адрес панели недоступен — используется публичный адрес.")
			if errors.Is(host.client.TunnelError(), kaskad.ErrPanelCertificateChanged) {
				message = ktext("The in-tunnel panel certificate differs from the saved one; the public address is used instead.",
					"Сертификат панели по внутреннему адресу отличается от сохранённого — используется публичный адрес.")
			}
			state.Problems = append(state.Problems, dashboard.Problem{
				Kind:    dashboard.KindPanelUnreachable,
				Message: message,
			})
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
	state.Subnets.Section = dashboard.Section{
		Available: subnetsAvailable,
		Loaded:    host.subnetsLoaded,
		Editable:  subnetsAvailable && host.subnetsLoaded && host.isAdmin && canEdit,
		Dirty:     host.subnets.Dirty() || host.subnetsPending,
		CanApply:  subnetsAvailable && host.isAdmin && (host.subnets.Dirty() || host.subnetsPending) && canEdit,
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
	state.Apps.VPNOnlyAvailable = vpnOnlyAvailable()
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
		Driver: host.driverStatusLocked(),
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

// syncPanelRouteLocked points the panel client at the in-tunnel address while
// this PC's panel profile is connected. The choice follows that profile, not
// the tunnel currently selected as primary: another tunnel can be in focus
// while the panel profile keeps running. It runs on every snapshot, so
// recovery after a reconnect needs no extra wiring.
func (host *dashboardHost) syncPanelRouteLocked() {
	client := host.client
	if client == nil {
		return
	}
	gateway := ""
	if host.own.ID > 0 {
		if name := strings.TrimSpace(host.settings.OwnTunnelName); name != "" &&
			host.tunnelStates[strings.ToLower(name)] == manager.TunnelStarted {
			gateway = strings.TrimSpace(host.own.Gateway)
		}
	}
	if gateway == "" {
		host.panelRouteUp = false
		client.ConfigureTunnel("", "", nil)
		client.SetTunnelUp(false)
		return
	}
	if !host.panelRouteUp {
		// A fresh connection means the gateway route may work again.
		client.ResetTunnel()
	}
	host.panelRouteUp = true
	pin := host.settings.PanelPins[kaskad.PanelPinKey(client.Server(), gateway)]
	client.ConfigureTunnel(gateway, pin, func(gateway, pin string) {
		host.rememberPanelPin(client, gateway, pin)
	})
	client.SetTunnelUp(true)
}

// rememberPanelPin stores the certificate key learned on the first in-tunnel
// connection. The client calls it without holding its own lock.
func (host *dashboardHost) rememberPanelPin(client *kaskad.Client, gateway, pin string) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.client != client || pin == "" {
		return
	}
	key := kaskad.PanelPinKey(client.Server(), gateway)
	if host.settings.PanelPins[key] == pin {
		return
	}
	if host.settings.PanelPins == nil {
		host.settings.PanelPins = make(map[string]string)
	}
	host.settings.PanelPins[key] = pin
	if err := host.settings.Save(); err != nil {
		host.logger.Warn("cannot save the panel certificate pin", "error", err)
	}
}

func errOperationBusy() error {
	return errors.New(ktext("Wait for the current operation to finish.",
		"Дождитесь завершения текущей операции."))
}

func problemOrNil(err error) *dashboard.Problem {
	if err == nil {
		return nil
	}
	problem := localizeProblem(err)
	return &problem
}

// localizeProblem gives every failure a stable kind and a message in the
// interface language, matching the meaning of the native dialogs.
func localizeProblem(err error) dashboard.Problem {
	switch {
	case err == nil:
		return dashboard.Problem{}
	case errors.Is(err, dashboard.ErrRouteName):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Enter a name for the route.", "Введите название маршрута.")}
	case errors.Is(err, dashboard.ErrRoutePrefixes):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Enter at least one IP prefix.", "Введите хотя бы один IP-префикс.")}
	case errors.Is(err, dashboard.ErrAppPath):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске.")}
	case errors.Is(err, dashboard.ErrAppDuplicate):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("This application is already in the list.", "Это приложение уже есть в списке.")}
	case errors.Is(err, dashboard.ErrTooManyApps):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("The application list is full.", "Список приложений заполнен.")}
	case errors.Is(err, errAdminRequired):
		return dashboard.Problem{Kind: dashboard.KindAdminRequired,
			Message: ktext("A local profile and administrator access are required.",
				"Нужны локальный профиль и права администратора.")}
	case errors.Is(err, kaskad.ErrNoRoutes):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Select at least one route or the full tunnel.",
				"Выберите хотя бы один маршрут или полный туннель.")}
	case errors.Is(err, manager.ErrProfileIdentity):
		return dashboard.Problem{Kind: dashboard.KindIdentity,
			Message: ktext("The local profile changed. Refresh the account first.",
				"Локальный профиль изменился. Сначала обновите данные аккаунта.")}
	case errors.Is(err, manager.ErrPanelKeyChanged):
		return dashboard.Problem{Kind: dashboard.KindIdentity,
			Message: ktext("The key of a panel profile cannot be changed.",
				"Нельзя заменить ключ профиля, привязанного к панели.")}
	case errors.Is(err, manager.ErrTunnelChanging):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("Wait for the VPN to finish connecting or disconnecting.",
				"Дождитесь завершения подключения или отключения VPN.")}
	case errors.Is(err, manager.ErrRestartApproval):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("The VPN connected while editing. Apply again to confirm reconnecting.",
				"VPN подключился во время редактирования. Примените изменения ещё раз и подтвердите переподключение.")}
	case errors.Is(err, manager.ErrAppRoutingActive):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("Disconnect the VPN before editing application routing.",
				"Отключите VPN, прежде чем менять маршрутизацию приложений.")}
	case errors.Is(err, manager.ErrServiceStopTimeout):
		return dashboard.Problem{Kind: dashboard.KindTunnel,
			Message: ktext("Timed out waiting for the VPN service to stop.",
				"Не удалось дождаться остановки службы VPN.")}
	case (errors.Is(err, wgservices.ErrorAppVPNDriver) && !vpnOnlyAvailable()) ||
		strings.Contains(err.Error(), "VPN-only apps require the signed"):
		return dashboard.Problem{Kind: dashboard.KindDriverMissing,
			Message: ktext("VPN-only app routing needs the signed x64 routing driver.",
				"Для режима «Только выбранные приложения» нужен подписанный драйвер маршрутизации x64.")}
	case errors.Is(err, wgservices.ErrorAppVPNDriver):
		return dashboard.Problem{Kind: dashboard.KindTunnel,
			Message: ktext("Could not activate VPN-only application routing. See the log for details.",
				"Не удалось включить режим «Только выбранные приложения». Подробности в журнале.")}
	case errors.Is(err, wgservices.ErrorSplitTunnelConflict):
		return dashboard.Problem{Kind: dashboard.KindDriverMissing,
			Message: ktext("Application split tunneling is unavailable: another VPN client's driver is installed.",
				"Раздельный туннель недоступен: установлен драйвер другого VPN-клиента.")}
	}

	var httpErr *kaskad.HTTPError
	if errors.As(err, &httpErr) {
		return panelProblem(httpErr)
	}
	if errors.Is(err, kaskad.ErrRequestResultUnknown) {
		return dashboard.Problem{Kind: dashboard.KindPanelUnreachable,
			Message: ktext("The panel connection broke before the result was confirmed. Refresh the state before retrying.",
				"Связь с панелью прервалась до подтверждения результата. Обновите состояние перед повтором.")}
	}
	if strings.Contains(err.Error(), "cannot reach the Kaskad panel") {
		return dashboard.Problem{Kind: dashboard.KindPanelUnreachable,
			Message: ktext("The panel is unreachable. The last known state is kept.",
				"Панель недоступна. Показано последнее известное состояние.")}
	}
	message := err.Error()
	if kRussian() {
		message = localizeErrorText(message)
	}
	return dashboard.Problem{Kind: dashboard.KindTunnel, Message: message}
}

func panelProblem(failure *kaskad.HTTPError) dashboard.Problem {
	problem := dashboard.Problem{Kind: dashboard.KindPanel}
	switch {
	case failure.Status == 401 && failure.Path == "/api/login":
		problem.Message = ktext("Incorrect email or password, or the account is disabled.",
			"Неверная почта или пароль, либо аккаунт отключён.")
	case failure.Status == 401:
		problem.Message = ktext("Session expired or revoked. Sign in again.",
			"Сеанс истёк или отозван. Войдите снова.")
	case failure.Status == 409 && failure.Path == "/api/me/configs":
		problem.Message = ktext("The server could not create a configuration. Check your account's configuration limit.",
			"Сервер не смог создать конфигурацию. Проверьте лимит конфигураций аккаунта.")
	case failure.Status == 429:
		problem.Message = ktext("Too many attempts. Wait five minutes and try again.",
			"Слишком много попыток. Подождите пять минут и повторите.")
	case failure.Status == 503 && failure.Path == "/api/me/presets":
		problem.Message = ktext("The panel's route preset catalogue is not available yet.",
			"Каталог маршрутов панели пока недоступен.")
	case failure.Status == 400 && strings.HasSuffix(failure.Path, "/conf"):
		problem.Message = ktext("The configuration has no internet access or enabled subnets.",
			"У конфигурации нет доступа в интернет или включённых подсетей.")
	default:
		problem.Message = fmt.Sprintf(ktext("Panel request failed: HTTP %d.", "Запрос к панели завершился ошибкой: HTTP %d."),
			failure.Status)
	}
	return problem
}

// localizeErrorText translates the fixed manager messages the dashboard can
// surface through generic errors.
func localizeErrorText(text string) string {
	return strings.NewReplacer(
		"invalid CIDR", "Недопустимый адрес",
		"only IPv4 prefixes are allowed", "Разрешены только IPv4-префиксы",
		"the default route 0.0.0.0/0 is not allowed", "Маршрут 0.0.0.0/0 запрещён",
		"the selected routes cover the whole IPv4 space; use the full tunnel instead",
		"Выбранные маршруты покрывают весь IPv4; используйте полный туннель",
		fmt.Sprintf("more than %d route prefixes", kaskad.MaxRoutePrefixes),
		fmt.Sprintf("Слишком много маршрутов: не больше %d.", kaskad.MaxRoutePrefixes),
		"invalid routes for subnet ", "Недопустимые маршруты в подсети ",
		"invalid subnet prefix ", "Недопустимый префикс подсети ",
		"only one application routing mode may be configured",
		"Можно выбрать только один режим маршрутизации приложений.",
		"expected a local executable path", "Ожидается локальный путь к приложению",
	).Replace(text)
}

var vpnOnlyAvailable = sync.OnceValue(ivpnsplit.DriverInstalled)

// splitTunnelConflict names a split-tunnel driver installed by another VPN
// client, which blocks the application exclusions.
func splitTunnelConflict() string {
	for _, name := range []string{"MullvadVPN", "mullvad-split-tunnel", "AmneziaVPNSplitTunnel", "AmneziaWGAppSplit"} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
		if err == nil {
			key.Close()
			return name
		}
	}
	return ""
}

func splitTunnelConflictProblem(name string) dashboard.Problem {
	return dashboard.Problem{Kind: dashboard.KindDriverMissing,
		Message: fmt.Sprintf(ktext("Split tunneling is unavailable: another VPN client's driver is installed (%s).",
			"Раздельный туннель недоступен: установлен драйвер другого VPN-клиента (%s)."), name)}
}

// waitForTunnelStart waits for a restarted tunnel to report a connected state.
func waitForTunnelStart(ctx context.Context, tunnel *manager.Tunnel) error {
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := tunnel.State()
		if err != nil {
			return err
		}
		switch state {
		case manager.TunnelStarted:
			return nil
		case manager.TunnelStopped, manager.TunnelStopping:
			return errors.New(ktext("The VPN did not restart. Check the log.",
				"VPN не переподключился. Проверьте журнал."))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New(ktext("Timed out waiting for the VPN to start.",
				"Не удалось дождаться запуска VPN."))
		case <-ticker.C:
		}
	}
}
