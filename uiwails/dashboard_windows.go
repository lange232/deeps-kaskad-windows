//go:build windows

package uiwails

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Operation names stored in dashboardHost.busy and exposed to the frontend
// as State.Busy.
const (
	opSignIn      = "signin"
	opSignOut     = "signout"
	opSetup       = "setup"
	opTunnel      = "tunnel"
	opExits       = "exits"
	opSubnets     = "subnets"
	opRoutes      = "routes"
	opApps        = "apps"
	opDeviceExits = "device-exits"
	opDelete      = "delete"
	opImport      = "import"
	opImportLink  = "import-link"
	opEdit        = "edit"
	opDriver      = "driver"
)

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

	// questionDialog replaces the native confirmation in tests.
	questionDialog func(title, message, yesLabel, noLabel string) bool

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
	// the previous state update, so a reconnect clears the previous failure.
	panelRouteUp bool

	exits             kaskad.ExitDraft
	exitsLoaded       bool
	exitsErr          error
	exitOrderRevision uint64

	subnets                kaskad.SubnetDraft
	subnetsLoaded          bool
	subnetsErr             error
	subnetsPending         bool
	subnetReconnectPending bool
	subnetRevision         uint64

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
	var client *kaskad.Client
	if err == nil && settings.Token != "" && settings.ExpiresAt > time.Now().Unix() {
		loaded, clientErr := kaskad.New(settings.Server, settings.Token)
		if clientErr == nil {
			client = loaded
		}
	}
	if err == nil {
		host.own = settings.OwnConfig
		host.catalog, host.catalogETag = loadCachedCatalog(settings)
		host.primaryLoading = host.primaryName() != "" || host.primaryKey() != ""
	}
	host.setPanelClientLocked(client)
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
