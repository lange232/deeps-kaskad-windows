//go:build windows

package uiwails

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
)

// Device reads belong to the account, even when another profile is selected.
func (host *dashboardHost) sessionContextLocked() context.Context {
	if host.sessionReads == nil {
		parent := host.lifetime
		if parent == nil {
			parent = context.Background()
		}
		host.sessionReads, host.cancelSession = context.WithCancel(parent)
	}
	return host.sessionReads
}

// Selection changes cancel reads, never writes that may already be committed.
func (host *dashboardHost) readContextLocked() context.Context {
	if host.reads == nil {
		host.reads, host.cancelReads = context.WithCancel(host.sessionContextLocked())
	}
	return host.reads
}

func (host *dashboardHost) invalidateSessionLocked() {
	if host.cancelSession != nil {
		host.cancelSession()
		host.sessionReads, host.cancelSession = nil, nil
	}
	host.invalidateReadsLocked()
	host.accountRevision++
}

func requestReadContext(parent, request context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	stop := context.AfterFunc(request, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (host *dashboardHost) invalidateReadsLocked() {
	if host.cancelReads != nil {
		host.cancelReads()
		host.reads, host.cancelReads = nil, nil
	}
	host.refresh = nil
	host.selectionRequest++
}

type panelRefresh struct {
	ctx               context.Context
	client            *kaskad.Client
	settings          kaskad.Settings
	accountRevision   uint64
	exitOrderRevision uint64
	subnetRevision    uint64
	catalog           routeCatalog
}

func (host *dashboardHost) panelRefreshDue() bool {
	host.mu.Lock()
	defer host.mu.Unlock()
	limit := time.Minute
	if host.localState == manager.TunnelStarted {
		limit = 15 * time.Second
	}
	return host.client != nil && host.refresh == nil && host.busy == "" && time.Since(host.panelRefreshed) > limit
}

func (host *dashboardHost) requestPanelRefresh() {
	host.requestPanelRefreshMode(false)
}

func (host *dashboardHost) requestPanelRefreshMode(forceCatalog bool) {
	if job := host.beginPanelRefresh(); job != nil {
		go host.refreshPanel(job, forceCatalog)
	}
}

func (host *dashboardHost) beginPanelRefresh() *panelRefresh {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.refresh != nil || host.client == nil || host.busy == opSignOut || host.busy == opSetup || host.busy == opSignIn {
		return nil
	}
	host.refresh = &panelRefresh{
		ctx: host.readContextLocked(), client: host.client, settings: host.settings,
		accountRevision: host.accountRevision, exitOrderRevision: host.exitOrderRevision,
		subnetRevision: host.subnetRevision, catalog: host.routeCatalog,
	}
	return host.refresh
}

func (host *dashboardHost) currentRefreshLocked(job *panelRefresh) bool {
	return host.refresh == job && job.ctx.Err() == nil && host.client == job.client &&
		host.accountRevision == job.accountRevision && host.settings.Server == job.settings.Server &&
		host.settings.Email == job.settings.Email && host.settings.OwnConfig.ID == job.settings.OwnConfig.ID
}

type panelResult struct {
	account        kaskad.Account
	own            kaskad.Config
	exits          []kaskad.Exit
	subnets        []kaskad.Subnet
	exitsErr       error
	subnetsErr     error
	catalogErr     error
	catalog        kaskad.PresetCatalog
	etag           string
	catalogFetched bool
}

func (job *panelRefresh) fetch(forceCatalog bool) (panelResult, error) {
	ctx, cancel := context.WithTimeout(job.ctx, 20*time.Second)
	defer cancel()
	var result panelResult
	account, err := job.client.Me(ctx)
	if err != nil {
		return result, err
	}
	result.account = account
	result.own = ownConfigFor(account, job.settings.DeviceID, job.settings.OwnConfig.ID)
	if id := result.own.ID; id > 0 {
		result.exits, result.exitsErr = job.client.Exits(ctx, id)
		result.subnets, result.subnetsErr = job.client.Subnets(ctx, id)
	}
	result.catalog, result.etag, result.catalogFetched, result.catalogErr = job.refreshCatalog(ctx, forceCatalog)
	return result, nil
}

func (host *dashboardHost) refreshPanel(job *panelRefresh, forceCatalog bool) {
	result, err := job.fetch(forceCatalog)
	if result.catalogFetched {
		host.catalogWriteMu.Lock()
		defer host.catalogWriteMu.Unlock()
	}
	if host.finishPanelRefresh(job, result, err) && result.catalogFetched {
		if err := kaskad.SaveCachedCatalog(job.client.Server(), job.settings.Email, result.catalog, result.etag); err != nil {
			host.logger.Debug("cannot save the preset catalogue", "error", err)
		}
	}
}

func (host *dashboardHost) finishPanelRefresh(job *panelRefresh, result panelResult, err error) bool {
	host.mu.Lock()
	defer host.mu.Unlock()
	current := host.currentRefreshLocked(job)
	if host.refresh == job {
		host.refresh = nil
	}
	if !current {
		return false
	}
	if err != nil {
		if host.panelFailedLocked(err) {
			_ = host.settings.Save()
		}
		return false
	}
	host.applyPanelLocked(job, result)
	return true
}

func (host *dashboardHost) applyPanelLocked(job *panelRefresh, result panelResult) {
	own := result.own
	host.panelRefreshed = time.Now()
	host.panelErr = nil
	host.account = result.account
	// This snapshot supersedes any device refresh still in flight.
	host.accountRevision++
	host.devicesRefreshErr = nil

	changed := false
	current := host.settings
	if own.ID == 0 {
		// The account no longer lists this PC's configuration; drop the
		// saved identity and selections instead of writing to a dead id.
		if current.OwnConfig.ID != 0 || current.OwnTunnelName != "" || current.OwnTunnelKey != "" {
			current.OwnConfig = kaskad.Config{}
			current.OwnTunnelName, current.OwnTunnelKey = "", ""
			current.RouteConfigID, current.RouteOriginalIP = 0, nil
			current.SubnetRouteConfigID, current.SubnetManagedRoutes = 0, nil
			current.PendingSubnetRoutes = nil
			current.RouteSelection = kaskad.RouteSelection{}
			changed = true
		}
	} else if own.ID != current.OwnConfig.ID {
		// A different panel configuration replaces every saved selection.
		current.RouteConfigID, current.RouteOriginalIP = 0, nil
		current.SubnetRouteConfigID, current.SubnetManagedRoutes = 0, nil
		current.PendingSubnetRoutes = nil
		current.RouteSelection = kaskad.RouteSelection{}
		current.OwnConfig = own
		changed = true
	} else if own.ID > 0 && !reflect.DeepEqual(current.OwnConfig, own) {
		current.OwnConfig = own
		changed = true
	}
	if changed {
		if err := current.Save(); err != nil {
			host.panelErr = err
		} else {
			host.settings = current
		}
	}
	ownChanged := host.own.ID != own.ID
	host.own = own
	if ownChanged {
		host.invalidateReadsLocked()
		host.exits = kaskad.ExitDraft{}
		host.exitsLoaded = false
		host.subnetState = subnetState{}
	}

	// A refresh that started before the order was saved can carry the old order.
	if ownChanged || host.exitOrderRevision == job.exitOrderRevision {
		if result.exitsErr == nil {
			host.exits.Refresh(result.exits)
			host.exitsLoaded = own.ID > 0
		}
		host.exitsErr = result.exitsErr
	}
	if ownChanged || host.subnetRevision == job.subnetRevision {
		if result.subnetsErr == nil {
			host.subnets.Refresh(result.subnets)
			host.subnetsLoaded = own.ID > 0
			if !host.subnetReconnectPending && host.settings.PendingSubnetRoutes == nil {
				host.subnetsErr = nil
			}
		} else {
			host.subnetsErr = result.subnetsErr
		}
	}
	if result.catalogFetched {
		host.catalog = result.catalog
		host.catalogETag = result.etag
		host.catalogFetched = time.Now()
		host.catalogErr = nil
	} else if result.catalogErr != nil {
		if len(host.catalog.Presets) == 0 {
			host.catalogErr = result.catalogErr
		} else {
			host.catalog.Stale = true
			host.catalogErr = nil
		}
	}

	// Recompute the route baseline and the subnet drift marker with the new
	// catalogue and profile.
	if host.profile != nil {
		host.syncDraftsLocked(host.profileID)
	}
	host.syncPanelRouteLocked()
}

// refreshCatalog fetches the preset catalogue with a conditional request.
func (job *panelRefresh) refreshCatalog(ctx context.Context, force bool) (kaskad.PresetCatalog, string, bool, error) {
	cached, etag := job.catalog.catalog, job.catalog.catalogETag
	fresh := len(cached.Presets) > 0 && !force && time.Since(job.catalog.catalogFetched) < 24*time.Hour
	if fresh {
		return cached, etag, false, nil
	}

	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	catalog, newTag, notModified, err := job.client.Presets(requestCtx, etag)
	if notModified {
		return cached, etag, false, nil
	}
	if err != nil {
		return cached, etag, false, err
	}
	return catalog, newTag, true, nil
}

// panelFailedLocked reports whether the cleared credentials must be persisted.
func (host *dashboardHost) panelFailedLocked(err error) bool {
	var failure *kaskad.HTTPError
	if errors.As(err, &failure) && failure.Status == 401 {
		host.clearSessionLocked()
		return true
	}
	host.panelRefreshed = time.Now()
	host.panelErr = err
	return false
}

// ownConfigFor finds this PC's panel configuration: by device id first, then
// by the id stored at the last successful match.
func ownConfigFor(account kaskad.Account, device string, previousID int) kaskad.Config {
	for _, config := range account.Configs {
		if device != "" && strings.EqualFold(config.DeviceID, device) {
			return config
		}
	}
	for _, config := range account.Configs {
		if config.ID == previousID {
			return config
		}
	}
	return kaskad.Config{}
}

// syncPanelRouteLocked points the panel client at the in-tunnel address while
// this PC's panel profile is connected. The choice follows that profile, not
// the tunnel currently selected as primary: another tunnel can be in focus
// while the panel profile keeps running. Session, profile and tunnel-state
// handlers call it after changing their state, so snapshots stay read-only.
func (host *dashboardHost) syncPanelRouteLocked() {
	client := host.client
	if client == nil {
		return
	}
	gateway := ""
	if host.own.ID > 0 && host.tunnelStates[strings.ToLower(host.settings.OwnTunnelName)] == manager.TunnelStarted {
		for name, key := range host.tunnelKeys {
			if host.settings.MatchesOwnTunnel(name, key) {
				gateway = strings.TrimSpace(host.own.Gateway)
				break
			}
		}
	}
	if gateway == "" {
		host.clearPanelRouteLocked(client)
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

// clearPanelRouteLocked detaches a panel client from the in-tunnel address
// and resets the reconnect marker.
func (host *dashboardHost) clearPanelRouteLocked(client *kaskad.Client) {
	if client != nil {
		client.ConfigureTunnel("", "", nil)
		client.SetTunnelUp(false)
	}
	host.panelRouteUp = false
}

// setPanelClientLocked swaps the panel session and updates the route from the
// current tunnel state. The caller holds host.mu.
func (host *dashboardHost) setPanelClientLocked(client *kaskad.Client) {
	if host.client != client {
		host.invalidateSessionLocked()
		host.clearPanelRouteLocked(host.client)
		host.client = client
	}
	host.syncPanelRouteLocked()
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
	if host.settings.PanelPins[key] != "" {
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
