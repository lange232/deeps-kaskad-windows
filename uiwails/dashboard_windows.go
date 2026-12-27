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

// The host coordinates operations across domains. mu protects the embedded
// state and cross-domain transitions, except for explicitly separate locks.
// Never copy the host: the installer and update checks own synchronization.
type dashboardHost struct {
	app            *application.App
	logger         *slog.Logger
	isAdmin        bool
	quit           func()
	window         func() *application.WebviewWindow
	questionDialog func(title, message, yesLabel, noLabel string) bool

	mu sync.Mutex
	// Serialize catalogue publication and disk writes without holding mu
	// during file I/O. Acquire before mu, never from a locked handler.
	catalogWriteMu sync.Mutex
	revision       uint64
	busy           string
	problems       []dashboard.Problem

	sessionState
	tunnelInventory
	primaryView
	panelState
	deviceState
	applicationState
	subnetState
	routeCatalog
	advancedState
	updateState
}

type updateState struct {
	update        *version.Update
	updateChecks  updateCheckGroup
	installerBusy atomic.Bool

	// installJob is the background MSI download, if any. It is guarded by
	// installMu; the installer running state lives in installerBusy.
	installMu  sync.Mutex
	installJob *installJob
}

type sessionState struct {
	lifetime        context.Context
	sessionReads    context.Context
	cancelSession   context.CancelFunc
	reads           context.Context
	cancelReads     context.CancelFunc
	settings        kaskad.Settings
	storageErr      error
	client          *kaskad.Client
	account         kaskad.Account
	accountRevision uint64
	own             kaskad.Config
}

type tunnelInventory struct {
	tunnels             []manager.Tunnel
	tunnelStates        map[string]manager.TunnelState
	tunnelFailures      map[string]bool
	tunnelStatesChecked time.Time
	tunnelKeys          map[string]string
	tunnelKeysRevision  uint64
	tunnelTraffic       map[string]dashboard.TunnelTraffic
	trafficChecked      time.Time
	selectionRequest    uint64
	primaryViews        map[primarySelection]primaryView
	primaryLoading      bool
}

type advancedState struct {
	advancedNotice       *dashboard.Message
	driverDisablePending bool
	driverStatus         dashboard.DriverStatus
	driverChecked        time.Time
	driverReadMu         sync.Mutex
	driverGeneration     uint64
}

type panelState struct {
	refresh        *panelRefresh
	panelErr       error
	panelRefreshed time.Time
	// panelRouteUp remembers whether the panel's in-tunnel address was used on
	// the previous state update, so a reconnect clears the previous failure.
	panelRouteUp bool

	exits             kaskad.ExitDraft
	exitsLoaded       bool
	exitsErr          error
	exitOrderRevision uint64
}

type deviceState struct {
	devicesErr        error
	devicesRefreshErr error
}

// The scan cache has its own lock; the save generation spans profile switches.
type applicationState struct {
	index            appIndex
	appsSaveRevision uint64
}

type subnetState struct {
	subnets                kaskad.SubnetDraft
	subnetsLoaded          bool
	subnetsErr             error
	subnetsPending         bool
	subnetReconnectPending bool
	subnetRevision         uint64
}

type routeCatalog struct {
	catalog        kaskad.PresetCatalog
	catalogETag    string
	catalogErr     error
	catalogFetched time.Time
}

// primaryView keeps the last resolved data and uncommitted changes together.
// Inactive views are kept in memory and aren't refreshed.
type primaryView struct {
	local           *manager.Tunnel
	localState      manager.TunnelState
	profile         *dashboard.Profile
	profileID       string
	advancedDetails *dashboard.TunnelDetails
	routeState
	profileApps
}

type routeState struct {
	routes                dashboard.RouteDraft
	routeErr              error
	routeReconnectPending bool
}

type profileApps struct {
	apps    dashboard.AppsDraft
	appsErr error
}

type primarySelection struct {
	name, key string
	panel     bool
	configID  int
}

func newDashboardHost(app *application.App, logger *slog.Logger, isAdmin bool, quit func(), window func() *application.WebviewWindow) *dashboardHost {
	return &dashboardHost{
		app:     app,
		logger:  logger,
		isAdmin: isAdmin,
		quit:    quit,
		window:  window,
		tunnelInventory: tunnelInventory{
			tunnelKeys:     make(map[string]string),
			tunnelStates:   make(map[string]manager.TunnelState),
			tunnelFailures: make(map[string]bool),
			primaryViews:   make(map[primarySelection]primaryView),
		},
	}
}

// start loads the saved session and keeps the snapshot fresh.
func (host *dashboardHost) start(ctx context.Context) {
	host.mu.Lock()
	host.lifetime = ctx
	host.mu.Unlock()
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
				if host.panelRefreshDue() {
					host.requestPanelRefresh()
				}
			}
		}
	}()
}

func (host *dashboardHost) loadSettings() {
	settings, err := kaskad.LoadSettings()
	var client *kaskad.Client
	if err == nil && settings.Token != "" && settings.ExpiresAt > time.Now().Unix() {
		loaded, clientErr := kaskad.New(settings.Server, settings.Token)
		if clientErr == nil {
			client = loaded
		}
	}
	var catalog kaskad.PresetCatalog
	var etag string
	if err == nil {
		catalog, etag = loadCachedCatalog(settings)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	host.settings, host.storageErr = settings, err
	if err == nil {
		host.own = settings.OwnConfig
		host.catalog, host.catalogETag = catalog, etag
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
