//go:build windows

package uiwails

import (
	"slices"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

// recordTunnelChange keeps service failures scoped to the affected tunnel.
// Notifications can arrive while a local refresh is reading older states.
func (host *dashboardHost) recordTunnelChange(name string, state manager.TunnelState, err error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.tunnelStatesChecked = time.Now()
	key := strings.ToLower(name)
	host.tunnelStates[key] = state
	if strings.EqualFold(name, host.settings.OwnTunnelName) {
		host.syncPanelRouteLocked()
	}
	if err != nil {
		host.tunnelFailures[key] = true
	} else {
		delete(host.tunnelFailures, key)
	}
	if host.local != nil && strings.EqualFold(host.local.Name, name) {
		host.localState = state
		if state == manager.TunnelStarted && err == nil {
			if host.routeReconnectPending {
				host.routeReconnectPending = false
				if !host.routes.Dirty() {
					host.routeErr = nil
				}
			}
			if host.subnetReconnectPending {
				host.subnetReconnectPending = false
				if !host.subnetApplyPendingLocked() {
					host.subnetsErr = nil
				}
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
	host.syncPanelRouteLocked()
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
	host.syncPanelRouteLocked()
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
