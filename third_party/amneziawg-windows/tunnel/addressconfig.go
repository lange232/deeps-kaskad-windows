/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package tunnel

import (
	"bytes"
	"fmt"
	"log"
	"net"
	"sort"

	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"golang.org/x/sys/windows"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func cleanupAddressesOnDisconnectedInterfaces(family winipcfg.AddressFamily, addresses []net.IPNet) {
	if len(addresses) == 0 {
		return
	}
	includedInAddresses := func(a net.IPNet) bool {
		// TODO: this makes the whole algorithm O(n^2). But we can't stick net.IPNet in a Go hashmap. Bummer!
		for _, addr := range addresses {
			ip := addr.IP
			if ip4 := ip.To4(); ip4 != nil {
				ip = ip4
			}
			mA, _ := addr.Mask.Size()
			mB, _ := a.Mask.Size()
			if bytes.Equal(ip, a.IP) && mA == mB {
				return true
			}
		}
		return false
	}
	interfaces, err := winipcfg.GetAdaptersAddresses(family, winipcfg.GAAFlagDefault)
	if err != nil {
		return
	}
	for _, iface := range interfaces {
		if iface.OperStatus == winipcfg.IfOperStatusUp {
			continue
		}
		for address := iface.FirstUnicastAddress; address != nil; address = address.Next {
			ip := address.Address.IP()
			ipnet := net.IPNet{IP: ip, Mask: net.CIDRMask(int(address.OnLinkPrefixLength), 8*len(ip))}
			if includedInAddresses(ipnet) {
				log.Printf("Cleaning up stale address %s from interface ‘%s’", ipnet.String(), iface.FriendlyName())
				iface.LUID.DeleteIPAddress(ipnet)
			}
		}
	}
}

func appVPNDefaultRoute(family winipcfg.AddressFamily) winipcfg.RouteData {
	zero := net.IPv6zero
	bits := 128
	if family == windows.AF_INET {
		zero = net.IPv4zero.To4()
		bits = 32
	}
	return winipcfg.RouteData{
		Destination: net.IPNet{IP: zero, Mask: net.CIDRMask(0, bits)},
		NextHop:     zero,
		Metric:      9999,
	}
}

func appVPNActiveRoutes(config *conf.Config, family winipcfg.AddressFamily) []winipcfg.RouteData {
	var routes []winipcfg.RouteData
	for _, address := range config.Interface.Addresses {
		if (address.IP.To4() != nil) == (family == windows.AF_INET) {
			routes = append(routes, appVPNDefaultRoute(family))
			break
		}
	}
	// The profile's DNS servers must be reachable through the tunnel, including
	// for applications that resolve names without the shared Windows resolver.
	for _, value := range config.Interface.DNS {
		if route, ok := appVPNDNSRoute(value, family); ok {
			routes = append(routes, route)
		}
	}
	return routes
}

func configureInterface(family winipcfg.AddressFamily, conf *conf.Config, tun *tun.NativeTun) error {
	luid := winipcfg.LUID(tun.LUID())
	// A disabled application policy must use the normal profile routes and DNS.
	vpnOnly := conf.VPNOnlyRouting()
	activeApps := vpnOnly && len(conf.ActiveApps()) > 0

	estimatedRouteCount := 0
	for _, peer := range conf.Peers {
		estimatedRouteCount += len(peer.AllowedIPs)
	}
	routes := make([]winipcfg.RouteData, 0, estimatedRouteCount)
	addresses := make([]net.IPNet, len(conf.Interface.Addresses))
	var haveV4Address, haveV6Address bool
	for i, addr := range conf.Interface.Addresses {
		addresses[i] = addr.IPNet()
		if vpnOnly {
			// A connected subnet route would outrank the direct default route.
			bits := int(addr.Bits())
			addresses[i].Mask = net.CIDRMask(bits, bits)
		}
		if addr.Bits() == 32 {
			haveV4Address = true
		} else if addr.Bits() == 128 {
			haveV6Address = true
		}
	}

	foundDefault4 := false
	foundDefault6 := false
	if vpnOnly {
		// Only sockets bound to the tunnel source should need this high-cost
		// default route. AllowedIPs still applies inside WireGuard. With every
		// application switched off, install only the explicit shared routes.
		for _, value := range conf.EffectiveSharedSubnets() {
			route, err := appVPNSharedSubnetRoute(value)
			if err != nil {
				return err
			}
			routes = append(routes, route)
		}
		if activeApps {
			routes = append(routes, appVPNActiveRoutes(conf, family)...)
		}
	} else {
		for _, peer := range conf.Peers {
			for _, allowedip := range peer.AllowedIPs {
				allowedip.MaskSelf()
				if (allowedip.Bits() == 32 && !haveV4Address) || (allowedip.Bits() == 128 && !haveV6Address) {
					continue
				}
				route := winipcfg.RouteData{
					Destination: allowedip.IPNet(),
					Metric:      0,
				}
				if allowedip.Bits() == 32 {
					if allowedip.Cidr == 0 {
						foundDefault4 = true
					}
					route.NextHop = net.IPv4zero
				} else if allowedip.Bits() == 128 {
					if allowedip.Cidr == 0 {
						foundDefault6 = true
					}
					route.NextHop = net.IPv6zero
				}
				routes = append(routes, route)
			}
		}
	}

	err := luid.SetIPAddressesForFamily(family, addresses)
	if err == windows.ERROR_OBJECT_ALREADY_EXISTS {
		cleanupAddressesOnDisconnectedInterfaces(family, addresses)
		err = luid.SetIPAddressesForFamily(family, addresses)
	}
	if err != nil {
		return err
	}

	deduplicatedRoutes := make([]*winipcfg.RouteData, 0, len(routes))
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Metric != routes[j].Metric {
			return routes[i].Metric < routes[j].Metric
		}
		if c := bytes.Compare(routes[i].NextHop, routes[j].NextHop); c != 0 {
			return c < 0
		}
		if c := bytes.Compare(routes[i].Destination.IP, routes[j].Destination.IP); c != 0 {
			return c < 0
		}
		if c := bytes.Compare(routes[i].Destination.Mask, routes[j].Destination.Mask); c != 0 {
			return c < 0
		}
		return false
	})
	for i := 0; i < len(routes); i++ {
		if i > 0 && routes[i].Metric == routes[i-1].Metric &&
			bytes.Equal(routes[i].NextHop, routes[i-1].NextHop) &&
			bytes.Equal(routes[i].Destination.IP, routes[i-1].Destination.IP) &&
			bytes.Equal(routes[i].Destination.Mask, routes[i-1].Destination.Mask) {
			continue
		}
		deduplicatedRoutes = append(deduplicatedRoutes, &routes[i])
	}

	if !vpnOnly && !conf.Interface.TableOff {
		if err := luid.SetRoutesForFamily(family, deduplicatedRoutes); err != nil {
			return err
		}
	}

	ipif, err := luid.IPInterface(family)
	if err != nil {
		return err
	}
	if conf.Interface.MTU > 0 {
		ipif.NLMTU = uint32(conf.Interface.MTU)
		tun.ForceMTU(int(ipif.NLMTU))
	}
	if family == windows.AF_INET {
		if foundDefault4 {
			ipif.UseAutomaticMetric = false
			ipif.Metric = 0
		}
	} else if family == windows.AF_INET6 {
		if foundDefault6 {
			ipif.UseAutomaticMetric = false
			ipif.Metric = 0
		}
		ipif.DadTransmits = 0
		ipif.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
	}
	if vpnOnly {
		ipif.WeakHostSend = false
		ipif.WeakHostReceive = false
	}
	err = ipif.Set()
	if err != nil {
		return err
	}
	if vpnOnly {
		if err := luid.SetRoutesForFamily(family, deduplicatedRoutes); err != nil {
			return err
		}
		if !activeApps {
			return luid.SetDNS(family, nil, nil)
		}
	}

	// The resolver is shared by every process, so it always follows the
	// profile's DNS servers; in the VPN-only mode their host routes above keep
	// those queries inside the tunnel.
	return luid.SetDNS(family, conf.Interface.DNS, conf.Interface.DNSSearch)
}

func enableFirewall(conf *conf.Config, tun *tun.NativeTun, splitTunnel bool, managementIP net.IP) error {
	doNotRestrict := true
	if len(conf.Peers) == 1 && !conf.Interface.TableOff {
	nextallowedip:
		for _, allowedip := range conf.Peers[0].AllowedIPs {
			if allowedip.Cidr == 0 {
				for _, b := range allowedip.IP {
					if b != 0 {
						continue nextallowedip
					}
				}
				doNotRestrict = false
				break
			}
		}
	}
	log.Println("Enabling firewall rules")
	if splitTunnel {
		if doNotRestrict || !hasDefaultRoute(windows.AF_INET, conf.Peers) {
			return fmt.Errorf("application exclusions require one peer, a default IPv4 route and the kill switch")
		}
		return firewall.EnableSplitTunnelFirewall(tun.LUID(), conf.Interface.DNS, managementIP)
	}
	return firewall.EnableFirewall(tun.LUID(), doNotRestrict, conf.Interface.DNS)
}
