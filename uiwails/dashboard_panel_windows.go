//go:build windows

package uiwails

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
)

// requestPanelRefresh starts one background refresh at a time. All panel I/O
// happens off the request path so the dashboard keeps answering instantly.
func (host *dashboardHost) requestPanelRefresh() {
	host.requestPanelRefreshMode(false)
}

func (host *dashboardHost) requestPanelRefreshMode(forceCatalog bool) {
	host.mu.Lock()
	if host.panelBusy || host.client == nil {
		host.mu.Unlock()
		return
	}
	host.panelBusy = true
	host.mu.Unlock()

	go func() {
		host.refreshPanel(forceCatalog)
		host.mu.Lock()
		host.panelBusy = false
		host.mu.Unlock()
	}()
}

// refreshPanel reloads the account, exits, subnets and the preset catalogue.
// A failure keeps the last known rows: an unreachable panel must not drop the
// user's routing state.
func (host *dashboardHost) refreshPanel(forceCatalog bool) {
	host.mu.Lock()
	client := host.client
	settings := host.settings
	accountRevision := host.accountRevision
	exitOrderRevision := host.exitOrderRevision
	subnetRevision := host.subnetRevision
	host.mu.Unlock()
	if client == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	account, err := client.Me(ctx)
	if err != nil {
		host.panelFailed(client, accountRevision, err)
		return
	}

	own := ownConfigFor(account, settings.DeviceID, settings.OwnConfig.ID)
	var (
		exits      []kaskad.Exit
		exitsErr   error
		subnets    []kaskad.Subnet
		subnetsErr error
	)
	if own.ID > 0 {
		exits, exitsErr = client.Exits(ctx, own.ID)
		subnets, subnetsErr = client.Subnets(ctx, own.ID)
	} else {
		// This PC is no longer set up on the panel; clear the previous rows.
		exits, exitsErr = nil, nil
		subnets, subnetsErr = nil, nil
	}
	catalog, etag, catalogFetched, catalogErr := host.refreshCatalog(ctx, client, settings.Email, forceCatalog)

	host.mu.Lock()
	defer host.mu.Unlock()
	if host.client != client || host.accountRevision != accountRevision ||
		host.settings.Server != settings.Server || host.settings.Email != settings.Email {
		return
	}
	host.panelRefreshed = time.Now()
	host.panelErr = nil
	host.account = account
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
			current.RouteSelection = kaskad.RouteSelection{}
			changed = true
		}
	} else if own.ID != current.OwnConfig.ID {
		// A different panel configuration replaces every saved selection.
		current.RouteConfigID, current.RouteOriginalIP = 0, nil
		current.SubnetRouteConfigID, current.SubnetManagedRoutes = 0, nil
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
		host.exits = kaskad.ExitDraft{}
		host.exitsLoaded = false
	}

	// A refresh that started before the order was saved can carry the old order.
	if ownChanged || host.exitOrderRevision == exitOrderRevision {
		if exitsErr == nil {
			host.exits.Refresh(exits)
			host.exitsLoaded = own.ID > 0
		}
		host.exitsErr = exitsErr
	}
	if ownChanged || host.subnetRevision == subnetRevision {
		if subnetsErr == nil {
			host.subnets.Refresh(subnets)
			host.subnetsLoaded = own.ID > 0
			host.subnetsErr = nil
		} else {
			host.subnetsErr = subnetsErr
		}
	}
	if catalogFetched {
		host.catalog = catalog
		host.catalogETag = etag
		host.catalogFetched = time.Now()
		host.catalogErr = nil
	} else if catalogErr != nil {
		if len(host.catalog.Presets) == 0 {
			host.catalogErr = catalogErr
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
}

// refreshCatalog fetches the preset catalogue with a conditional request.
func (host *dashboardHost) refreshCatalog(ctx context.Context, client *kaskad.Client, email string, force bool) (kaskad.PresetCatalog, string, bool, error) {
	host.mu.Lock()
	cached, etag := host.catalog, host.catalogETag
	fresh := len(cached.Presets) > 0 && !force && time.Since(host.catalogFetched) < 24*time.Hour
	host.mu.Unlock()
	if fresh {
		return cached, etag, false, nil
	}

	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	catalog, newTag, notModified, err := client.Presets(requestCtx, etag)
	if notModified {
		return cached, etag, false, nil
	}
	if err != nil {
		return cached, etag, false, err
	}
	if saveErr := kaskad.SaveCachedCatalog(client.Server(), email, catalog, newTag); saveErr != nil {
		host.logger.Debug("cannot save the preset catalogue", "error", saveErr)
	}
	return catalog, newTag, true, nil
}

// panelFailed records a panel failure. A revoked session is cleared so the
// dashboard asks for a sign-in instead of retrying with a dead token.
func (host *dashboardHost) panelFailed(client *kaskad.Client, accountRevision uint64, err error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.client != client || host.accountRevision != accountRevision {
		return
	}
	host.panelRefreshed = time.Now()
	host.panelErr = err
	var failure *kaskad.HTTPError
	if errors.As(err, &failure) && failure.Status == 401 {
		host.settings.Token, host.settings.ExpiresAt = "", 0
		host.client = nil
		host.panelErr = nil
		_ = host.settings.Save()
	}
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
