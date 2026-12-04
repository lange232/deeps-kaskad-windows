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
	split **appSplit, blocks, permits **firewall.AppVPNRules) (err, rollbackErr error) {
	if !(*running).VPNOnlyRouting() || policy.Key != (*running).Interface.PrivateKey.Public().String() {
		return errors.New("the running tunnel no longer matches the VPN-only profile"), nil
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

	newBlocks, err := firewall.InstallAppVPNRules(newPaths, 0)
	if err != nil {
		return err, nil
	}
	newPermits, err := firewall.InstallAppVPNRules(newPaths, uint64(luid))
	if err != nil {
		newBlocks.Close()
		return err, nil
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
	if err := apply(&next); err != nil {
		rollbackErr = apply(*running)
		newPermits.Close()
		newBlocks.Close()
		return errors.Join(err, rollbackErr), rollbackErr
	}
	(*permits).Close()
	(*blocks).Close()
	*permits, *blocks = newPermits, newBlocks
	*running = &next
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
