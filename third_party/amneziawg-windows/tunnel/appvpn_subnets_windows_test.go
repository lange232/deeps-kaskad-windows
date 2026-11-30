package tunnel

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func TestAppVPNSubnetRequestLayout(t *testing.T) {
	prefixes := []netip.Prefix{
		netip.MustParsePrefix("10.204.0.0/24"),
		netip.MustParsePrefix("192.0.2.8/32"),
	}
	buf := appVPNAddressRequest(winipcfg.LUID(0x12345678), prefixes)
	if len(buf) != 312 || binary.LittleEndian.Uint64(buf[40:]) != 0x12345678 {
		t.Fatal("unexpected address request size or LUID")
	}
	if count := binary.LittleEndian.Uint32(buf[48:]); count != 2 {
		t.Fatalf("unexpected subnet count %d", count)
	}
	for i, want := range []struct {
		network uint32
		bits    uint32
	}{{0x0acc0000, 24}, {0xc0000208, 32}} {
		if got := binary.LittleEndian.Uint32(buf[56+i*8:]); got != want.network {
			t.Fatalf("subnet %d address = %#x, want %#x", i, got, want.network)
		}
		if got := binary.LittleEndian.Uint32(buf[60+i*8:]); got != want.bits {
			t.Fatalf("subnet %d prefix length = %d, want %d", i, got, want.bits)
		}
	}
}

func TestAppVPNSharedSubnetRoute(t *testing.T) {
	route, err := appVPNSharedSubnetRoute("10.204.0.8/24")
	if err != nil {
		t.Fatal(err)
	}
	if got := route.Destination.String(); got != "10.204.0.0/24" {
		t.Fatalf("route = %s", got)
	}
	if route.Metric != 0 || !route.NextHop.IsUnspecified() {
		t.Fatalf("unexpected route: %+v", route)
	}
	for _, invalid := range []string{"0.0.0.0/0", "fd00::/64", "invalid"} {
		if _, err := appVPNSharedSubnetRoute(invalid); err == nil {
			t.Fatalf("accepted route %q", invalid)
		}
	}
}
