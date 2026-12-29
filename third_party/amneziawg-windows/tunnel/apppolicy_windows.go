package tunnel

import (
	"errors"
	"net"
	"slices"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/ivpnsplit"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
	"golang.org/x/sys/windows"
)

type appPolicyRequest struct {
	policy services.AppPolicy
	reply  chan error
}

func receiveAppPolicies(listener net.Listener, requests chan<- appPolicyRequest, done <-chan struct{}) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		policy, err := services.ReadAppPolicy(conn)
		if err == nil {
			request := appPolicyRequest{policy: policy, reply: make(chan error, 1)}
			select {
			case requests <- request:
				select {
				case err = <-request.reply:
				case <-done:
					conn.Close()
					return
				}
			case <-done:
				conn.Close()
				return
			}
		}
		services.ReplyAppPolicy(conn, err)
		conn.Close()
	}
}

// changeAppPolicy runs on the service loop alongside the driver refresh. If a
// failed update cannot be rolled back, the caller stops the service; the
// manager's blocking rules survive that shutdown.
func changeAppPolicy(policy services.AppPolicy, running **conf.Config, watcher *interfaceWatcher, luid winipcfg.LUID,
	split **appSplit, blocks, permits **firewall.AppVPNRules, installed bool, managementIP net.IP) (err, rollbackErr error) {
	if policy.Key != (*running).Interface.PrivateKey.Public().String() {
		return errors.New("the running tunnel no longer matches the profile"), nil
	}
	if !(*running).VPNOnlyRouting() {
		return changeExclusionPolicy(policy, running, luid, split, installed, managementIP)
	}
	next := **running
	next.SetAppSelection(policy.Apps, true)
	next.DisabledApps = policy.OffApps
	if err := next.ValidateAppSelection(); err != nil {
		return err, nil
	}
	next.PruneDisabledApps()
	oldPaths, newPaths := (*running).ActiveApps(), next.ActiveApps()
	if slices.Equal(oldPaths, newPaths) {
		*running = &next
		return nil, nil
	}

	crossesEmpty := (len(oldPaths) == 0) != (len(newPaths) == 0)
	apply := func(config *conf.Config) error {
		// Configure routes before enabling redirection, or after disabling it.
		if crossesEmpty && len(config.ActiveApps()) > 0 {
			if err := watcher.setAppVPNNetwork(config, true); err != nil {
				return err
			}
		}
		if err := setAppVPNImages(split, config, luid); err != nil {
			return err
		}
		if crossesEmpty && len(config.ActiveApps()) == 0 {
			return watcher.setAppVPNNetwork(config, false)
		}
		return nil
	}
	return replaceAppRules(running, &next, blocks, permits, uint64(luid), firewall.InstallAppVPNRules, apply)
}

// changeExclusionPolicy updates an exclusion list while the tunnel is
// connected. The split driver changes its image set in place; adding the
// first exclusion also switches the WFP firewall to the split-capable mode.
func changeExclusionPolicy(policy services.AppPolicy, running **conf.Config, luid winipcfg.LUID,
	split **appSplit, installed bool, managementIP net.IP) (err, rollbackErr error) {
	previous := **running
	if previous.AppRoutingDisabled {
		return errors.New("application routing is disabled"), nil
	}
	next := previous
	next.SetAppSelection(policy.Apps, false)
	next.DisabledApps = policy.OffApps
	if next.AppRoutingDisabled {
		return errors.New("application routing cannot be changed live"), nil
	}
	if err := next.ValidateAppSelection(); err != nil {
		return err, nil
	}
	next.PruneDisabledApps()
	oldPaths, newPaths := previous.ActiveApps(), next.ActiveApps()
	if slices.Equal(oldPaths, newPaths) {
		*running = &next
		return nil, nil
	}
	paths, err := splitPathsFromApps(newPaths)
	if err != nil {
		return err, nil
	}
	if *split == nil {
		if len(paths) == 0 {
			*running = &next
			return nil, nil
		}
		prepared, err := firewall.PrepareSplitTunnelFirewall(uint64(luid), next.Interface.DNS, managementIP)
		if err != nil {
			return err, nil
		}
		driver, err := openAppSplit(paths, &next, installed, false)
		if err != nil {
			prepared.Discard()
			return err, nil
		}
		if err := driver.refresh(luid); err != nil {
			closeErr := driver.close()
			prepared.Discard()
			return err, closeErr
		}
		prepared.Activate()
		*split = driver
		*running = &next
		return nil, nil
	}
	err, rollbackErr = (*split).replaceExclusions(paths, luid)
	if err != nil {
		return err, rollbackErr
	}
	*running = &next
	return nil, nil
}

// Keep the previous selection protected until its replacement is active.
func replaceAppRules(running **conf.Config, next *conf.Config, blocks, permits **firewall.AppVPNRules, luid uint64,
	install func([]string, uint64) (*firewall.AppVPNRules, error), apply func(*conf.Config) error) (err, rollbackErr error) {
	paths := next.ActiveApps()
	newBlocks, err := install(paths, 0)
	if err != nil {
		return err, nil
	}
	newPermits, err := install(paths, luid)
	if err != nil {
		newBlocks.Close()
		return err, nil
	}
	if err := apply(next); err != nil {
		rollbackErr = apply(*running)
		newPermits.Close()
		newBlocks.Close()
		return errors.Join(err, rollbackErr), rollbackErr
	}
	(*permits).Close()
	(*blocks).Close()
	*permits, *blocks = newPermits, newBlocks
	*running = next
	return nil, nil
}

func setAppVPNImages(split **appSplit, config *conf.Config, luid winipcfg.LUID) error {
	paths := config.ActiveApps()
	switch {
	case len(paths) == 0:
		if *split == nil {
			return nil
		}
		err := (*split).close()
		*split = nil
		return err
	case *split == nil:
		driver, err := openAppSplit(nil, config, true, true)
		if err != nil {
			return err
		}
		*split = driver
	default:
		// IVPN's set-images command appends. Reapply the driver configuration
		// to remove old images and rebuild its running process list. The
		// WireGuard device and the app guards stay up.
		driver := *split
		driver.ivpnBlocked = false
		if err := driver.ivpn.Apply(ivpnsplit.StartupConfig(paths)); err != nil {
			return err
		}
		if err := driver.blockIVPN(); err != nil {
			return err
		}
	}
	err := (*split).refresh(luid)
	if errors.Is(err, errAppVPNAddressesUnavailable) {
		// The driver is blocking these applications until addresses recover.
		return nil
	}
	return err
}

func (iw *interfaceWatcher) setAppVPNNetwork(config *conf.Config, active bool) error {
	iw.setupMutex.Lock()
	defer iw.setupMutex.Unlock()

	luid := winipcfg.LUID(iw.tun.LUID())
	shared := config.EffectiveSharedSubnets()
	var result error
	for _, family := range []struct {
		id          winipcfg.AddressFamily
		initialized bool
	}{
		{windows.AF_INET, len(iw.changeCallbacks4) != 0},
		{windows.AF_INET6, len(iw.changeCallbacks6) != 0},
	} {
		if !family.initialized {
			continue
		}
		if !active {
			result = errors.Join(result, luid.SetDNS(family.id, nil, nil))
		}
		for _, route := range appVPNActiveRoutes(config, family.id) {
			if slices.Contains(shared, route.Destination.String()) {
				continue
			}
			if active {
				err := luid.AddRoute(route.Destination, route.NextHop, route.Metric)
				if !errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
					result = errors.Join(result, err)
				}
			} else {
				existing, err := luid.Route(route.Destination, route.NextHop)
				if err == nil && existing.Metric == route.Metric {
					err = existing.Delete()
				}
				if !errors.Is(err, windows.ERROR_NOT_FOUND) {
					result = errors.Join(result, err)
				}
			}
		}
		if active && result == nil {
			result = luid.SetDNS(family.id, config.Interface.DNS, config.Interface.DNSSearch)
		}
	}
	// Keep the policy for a family that appears after this update.
	if result == nil {
		next := *config
		iw.conf = &next
	}
	return result
}
