package tunnel

import (
	"fmt"
	"net"
	"net/netip"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
	"golang.org/x/sys/windows"
)

// appVPNDNSRoute pins one DNS server to the tunnel. Windows resolves names for
// every process through the same service, so in the VPN-only mode its queries
// must follow the tunnel; otherwise a selected application resolving its own
// names reaches the local DNS server only through the tunnel and fails.
func appVPNDNSRoute(value net.IP, family winipcfg.AddressFamily) (winipcfg.RouteData, bool) {
	if family == windows.AF_INET {
		if ip := value.To4(); ip != nil {
			return winipcfg.RouteData{
				Destination: net.IPNet{IP: ip, Mask: net.CIDRMask(32, 32)},
				NextHop:     net.IPv4zero,
				Metric:      0,
			}, true
		}
		return winipcfg.RouteData{}, false
	}
	if ip := value.To16(); ip != nil && value.To4() == nil {
		return winipcfg.RouteData{
			Destination: net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)},
			NextHop:     net.IPv6zero,
			Metric:      0,
		}, true
	}
	return winipcfg.RouteData{}, false
}

func appVPNSharedSubnetRoute(value string) (winipcfg.RouteData, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
		return winipcfg.RouteData{}, fmt.Errorf("invalid experimental shared subnet: %q", value)
	}
	prefix = prefix.Masked()
	address := prefix.Addr().As4()
	return winipcfg.RouteData{
		Destination: net.IPNet{IP: net.IP(address[:]), Mask: net.CIDRMask(prefix.Bits(), 32)},
		NextHop:     net.IPv4zero,
		Metric:      0,
	}, nil
}
