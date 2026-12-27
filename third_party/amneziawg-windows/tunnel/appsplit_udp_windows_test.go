package tunnel

import (
	"errors"
	"slices"
	"testing"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func TestExcludedUDPUplinkChange(t *testing.T) {
	// Identical addresses avoid driver I/O and exercise adapter replacement
	// even when the new network has the same IPv4 configuration.
	d := appSplit{active: true, excluded: []string{`C:\Apps\example.exe`}}
	var calls []uint64
	install := func(paths []string, luid uint64) (*firewall.AppVPNRules, error) {
		if !slices.Equal(paths, d.excluded) || d.udpRules != nil {
			t.Fatal("wrong selection or previous rules still active")
		}
		calls = append(calls, luid)
		if luid == 2 {
			return nil, errors.New("policy rejected")
		}
		return &firewall.AppVPNRules{}, nil
	}
	for _, id := range []winipcfg.LUID{1, 1, 2, 2, 3} {
		if err := d.refreshExclusions(d.last, id, install); err != nil {
			t.Fatal(err)
		}
		if (d.udpRules == nil) != (id == 2) || !d.active {
			t.Fatalf("unexpected fallback on uplink %d", id)
		}
	}
	if !slices.Equal(calls, []uint64{1, 2, 3}) {
		t.Fatalf("policy installations: %v", calls)
	}
	d.active = false
	if err := d.suspend(); err != nil || d.udpRules != nil || d.udpUplink != 0 {
		t.Fatal("suspend must forget the uplink and release the rules")
	}
}
