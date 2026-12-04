package tunnel

import (
	"fmt"
	"net"
	"net/netip"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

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
