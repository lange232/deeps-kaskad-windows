//go:build windows

package uiwails

import (
	"context"
	"errors"
	"log"
	"net/http"
	"reflect"
	"slices"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

func (host *dashboardHost) handleSubnetToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.busy == "" {
		if index := slices.IndexFunc(host.subnets.Rows, func(row kaskad.Subnet) bool { return row.ID == body.ID }); index >= 0 {
			host.subnets.Toggle(host.subnets.Rows[index])
			host.subnetsErr = nil
		}
	}
	host.mu.Unlock()
	writeState(w, host)
}

type subnetApplyPlan struct {
	plan        dashboard.SubnetPlan
	desired     []string
	ids         []int
	serverDirty bool
}

func (host *dashboardHost) subnetApplyPendingLocked() bool {
	return host.subnets.Dirty() || host.subnetsPending || host.subnetReconnectPending ||
		host.settings.PendingSubnetRoutes != nil
}

// Keep the last durable state on failure so a later settings write also
// preserves the recovery record.
func (host *dashboardHost) saveSubnetSettingsLocked(next kaskad.Settings, save func(kaskad.Settings) error) error {
	if err := save(next); err != nil {
		return err
	}
	host.settings = next
	return nil
}

// Resolve an interrupted update against the actual profile, never against
// the panel's current selection (which may already have changed).
func recoverSubnetOwnership(settings kaskad.Settings, profile dashboard.Profile, id int, key string) kaskad.Settings {
	pending := settings.PendingSubnetRoutes
	if pending == nil {
		return settings
	}
	settings.PendingSubnetRoutes = nil
	if pending.ConfigID != id || pending.Key != key || !profile.SinglePeer {
		return settings
	}
	actual, ok := dashboard.CanonicalRoutes(profile.AllowedIPs)
	expected, valid := dashboard.CanonicalRoutes(pending.Routes)
	shared, err := conf.NormalizeSharedSubnets(profile.SharedSubnets)
	if ok && valid && err == nil && slices.Equal(actual, expected) && slices.Equal(shared, pending.Shared) {
		settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = id, pending.Owned
	}
	return settings
}

func subnetLocalApplyError() error {
	return errors.New(ktext("Subnets saved on the server, but local routes were not fully applied. Retry.",
		"Подсети сохранены на сервере, но локальные маршруты применены не полностью. Повторите."))
}

// subnetApplyPlanLocked computes the server selection and the local route plan
// from one snapshot of the rows so both targets receive the same choice.
func (host *dashboardHost) subnetApplyPlanLocked(profile dashboard.Profile, settings kaskad.Settings, own kaskad.Config, rows []kaskad.Subnet) (subnetApplyPlan, error) {
	desired, err := kaskad.SubnetPrefixes(rows)
	if err != nil {
		return subnetApplyPlan{}, err
	}
	proxy := own.ProxyPrefix(profile.Addresses)
	warnf := log.Printf
	if host.logger != nil {
		warnf = host.logger.Warn
	}
	if own.Socks && proxy == "" {
		warnf("panel proxy is enabled but has no usable address", "gateway", own.Gateway)
	}
	desiredNormalized, err := sharedSubnetsWithProxy(desired, proxy, warnf)
	if err != nil {
		return subnetApplyPlan{}, err
	}
	currentNormalized, err := conf.NormalizeSharedSubnets(profile.SharedSubnets)
	if err != nil {
		return subnetApplyPlan{}, err
	}
	required := dashboard.ServerRoutes(profile, own.Gateway)
	if settings.RouteConfigID == own.ID && settings.RouteSelection.Split {
		selected, selectErr := settings.RouteSelection.AllowedIPs(host.catalog.Presets)
		if selectErr != nil && !errors.Is(selectErr, kaskad.ErrNoRoutes) {
			return subnetApplyPlan{}, selectErr
		}
		required = append(required, selected...)
	}
	var managed []string
	if settings.SubnetRouteConfigID == own.ID {
		managed = settings.SubnetManagedRoutes
	}
	plan, err := dashboard.PlanSubnets(dashboard.SubnetPlanInput{
		Profile:       profile,
		Required:      required,
		Managed:       managed,
		Desired:       desiredNormalized,
		CurrentShared: currentNormalized,
	})
	if err != nil {
		return subnetApplyPlan{}, err
	}
	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.Enabled {
			ids = append(ids, row.ID)
		}
	}
	return subnetApplyPlan{
		plan:        plan,
		desired:     desiredNormalized,
		ids:         ids,
		serverDirty: host.subnets.Dirty(),
	}, nil
}

// sameSubnetApplyStateLocked verifies that the account, profile and selection
// confirmed by the user did not change while the dialog was open.
func (host *dashboardHost) sameSubnetApplyStateLocked(client *kaskad.Client, own kaskad.Config, profile dashboard.Profile, settings kaskad.Settings, key, tunnelName string, rows []kaskad.Subnet) bool {
	return host.client == client && host.panelMode() && host.primaryKey() == key &&
		host.local != nil && host.local.Name == tunnelName &&
		host.profile != nil && reflect.DeepEqual(*host.profile, profile) &&
		host.own.ID == own.ID && host.own.DeviceID == own.DeviceID &&
		host.own.Gateway == own.Gateway && host.own.Socks == own.Socks &&
		host.own.Enabled == own.Enabled && host.own.IP == own.IP &&
		host.settings.Server == settings.Server && host.settings.Email == settings.Email &&
		host.settings.OwnTunnelName == settings.OwnTunnelName &&
		host.settings.OwnTunnelKey == settings.OwnTunnelKey &&
		host.settings.MainTunnelSource == settings.MainTunnelSource &&
		host.settings.MainTunnelName == settings.MainTunnelName &&
		host.settings.MainTunnelKey == settings.MainTunnelKey &&
		host.settings.RouteConfigID == settings.RouteConfigID &&
		dashboard.SameSelection(host.settings.RouteSelection, settings.RouteSelection) &&
		host.settings.SubnetRouteConfigID == settings.SubnetRouteConfigID &&
		slices.Equal(host.settings.SubnetManagedRoutes, settings.SubnetManagedRoutes) &&
		host.subnetsLoaded && kaskad.SameSubnetSelection(rows, host.subnets.SelectedRows())
}

func (host *dashboardHost) handleSubnetApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart bool `json:"restart"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	if host.busy != "" || host.client == nil || !host.panelMode() || host.local == nil || host.profile == nil ||
		host.own.ID <= 0 || host.primaryKey() == "" || !host.subnetsLoaded {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !host.subnetApplyPendingLocked() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !host.isAdmin {
		host.subnetsErr = errAdminRequired
		host.mu.Unlock()
		writeState(w, host)
		return
	}

	client, own := host.client, host.own
	tunnel, key := host.local, host.primaryKey()
	tunnelName := tunnel.Name
	if host.settings.PendingSubnetRoutes != nil {
		// The UI snapshot can still predate the service write on a fast retry.
		host.busy = opSubnets
		host.mu.Unlock()
		current, err := tunnel.StoredConfig()
		host.mu.Lock()
		host.busy = ""
		if err == nil && (!host.identityLocked(client, own.ID, key) || host.local == nil ||
			host.local.Name != tunnelName || current.Interface.PrivateKey.Public().String() != key) {
			err = manager.ErrProfileIdentity
		}
		if err != nil {
			host.subnetsErr = err
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		host.profile = profileFromConfig(current)
		next := recoverSubnetOwnership(host.settings, *host.profile, own.ID, key)
		if err := host.saveSubnetSettingsLocked(next, kaskad.Settings.Save); err != nil {
			host.subnetsErr = err
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		host.subnetsPending = host.subnetsNeedSyncLocked(host.profile)
		if !host.subnetApplyPendingLocked() {
			host.subnetsErr = nil
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}
	if host.subnetReconnectPending && !host.subnets.Dirty() && !host.subnetsPending {
		host.busy, host.subnetsErr = opSubnets, nil
		host.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := resumeRouteTunnel(ctx, tunnel, key)

			host.mu.Lock()
			host.busy = ""
			if !host.identityLocked(client, own.ID, key) {
				host.subnetsErr = manager.ErrProfileIdentity
				host.mu.Unlock()
				host.refreshLocal()
				return
			}
			if err != nil {
				host.subnetReconnectPending = true
				host.subnetsErr = subnetLocalApplyError()
			} else {
				host.subnetReconnectPending = false
				host.subnetsErr = nil
			}
			host.mu.Unlock()

			host.refreshLocal()
			host.requestPanelRefresh()
		}()
		writeState(w, host)
		return
	}

	profile := *host.profile
	settings := host.settings
	rows := host.subnets.SelectedRows()
	stored, err := host.subnetApplyPlanLocked(profile, settings, own, rows)
	if err != nil {
		host.subnetsErr = err
		host.mu.Unlock()
		writeState(w, host)
		return
	}

	restart := stored.plan.Changed && host.localState == manager.TunnelStarted
	if restart && !body.Restart {
		host.busy = opSubnets
		host.mu.Unlock()
		if !host.confirmReconnect() {
			host.mu.Lock()
			host.busy = ""
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		host.mu.Lock()
		if host.busy != opSubnets || !host.sameSubnetApplyStateLocked(client, own, profile, settings, key, tunnelName, rows) {
			host.busy = ""
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		profile = *host.profile
		settings = host.settings
		own = host.own
		client = host.client
		tunnel = host.local
		key = host.primaryKey()
		stored, err = host.subnetApplyPlanLocked(profile, settings, own, rows)
		if err != nil {
			host.busy = ""
			host.subnetsErr = err
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		restart = stored.plan.Changed && host.localState == manager.TunnelStarted
	}

	plan := stored.plan
	desired := stored.desired
	serverDirty := stored.serverDirty
	ids := stored.ids
	reconnect := host.subnetReconnectPending || restart
	// Write the intended ownership before changing either target. A failed
	// final registry write must not turn added routes into user-owned routes.
	if !slices.Equal(settings.SubnetManagedRoutes, plan.Owned) || settings.SubnetRouteConfigID != own.ID {
		next := host.settings
		next.PendingSubnetRoutes = &kaskad.SubnetRouteUpdate{
			ConfigID: own.ID, Key: key, Routes: plan.Routes, Shared: desired, Owned: plan.Owned,
		}
		if err := host.saveSubnetSettingsLocked(next, kaskad.Settings.Save); err != nil {
			host.busy = ""
			host.subnetsErr = err
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}
	host.busy, host.subnetsErr = opSubnets, nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()

		var serverErr, localErr error
		saved, restarted := false, false
		if serverDirty {
			serverErr = client.SetSubnets(ctx, own.ID, ids)
		}
		if serverErr == nil {
			switch {
			case plan.Changed:
				saved, restarted, localErr = tunnel.ApplyRoutesAndSubnets(key, plan.Routes, desired, restart)
				if restarted {
					localErr = errors.Join(localErr, waitForTunnelStart(ctx, tunnel))
				} else if saved && reconnect && localErr == nil {
					localErr = resumeRouteTunnel(ctx, tunnel, key)
				}
			case reconnect:
				localErr = resumeRouteTunnel(ctx, tunnel, key)
			}
		}

		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(client, own.ID, key) {
			host.subnetsErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			host.refreshLocal()
			return
		}
		host.subnetRevision++
		if serverErr != nil {
			if host.settings.PendingSubnetRoutes != nil {
				next := host.settings
				next.PendingSubnetRoutes = nil
				serverErr = errors.Join(serverErr, host.saveSubnetSettingsLocked(next, kaskad.Settings.Save))
			}
			host.subnetsErr = serverErr
			host.mu.Unlock()
			return
		}
		host.subnets.CommitSelection(rows)
		host.subnetsPending, host.subnetReconnectPending = dashboard.SubnetApplyOutcome(plan.Changed, reconnect, saved, localErr)
		if host.settings.PendingSubnetRoutes != nil && (saved || !plan.Changed) {
			updated := host.settings
			updated.SubnetRouteConfigID, updated.SubnetManagedRoutes = own.ID, plan.Owned
			updated.PendingSubnetRoutes = nil
			localErr = errors.Join(localErr, host.saveSubnetSettingsLocked(updated, kaskad.Settings.Save))
		}
		if localErr != nil {
			host.subnetsErr = subnetLocalApplyError()
		} else {
			host.subnetsErr = nil
		}
		host.mu.Unlock()

		host.refreshLocal()
		host.requestPanelRefresh()
	}()
	writeState(w, host)
}
