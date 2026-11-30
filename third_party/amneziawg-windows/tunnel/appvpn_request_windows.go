package tunnel

import (
	"encoding/binary"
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

// Callers validate the number and family of prefixes before encoding.
func appVPNAddressRequest(luid winipcfg.LUID, subnets []netip.Prefix) (addresses [312]byte) {
	binary.LittleEndian.PutUint64(addresses[40:], uint64(luid))
	binary.LittleEndian.PutUint32(addresses[48:], uint32(len(subnets)))
	for i, prefix := range subnets {
		address := prefix.Addr().As4()
		binary.LittleEndian.PutUint32(addresses[56+i*8:], binary.BigEndian.Uint32(address[:]))
		binary.LittleEndian.PutUint32(addresses[60+i*8:], uint32(prefix.Bits()))
	}
	return addresses
}
