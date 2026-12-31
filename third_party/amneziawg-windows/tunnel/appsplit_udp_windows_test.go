package tunnel

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func TestReplaceAppRules(t *testing.T) {
	first := &conf.Config{IncludedApps: []string{`C:\Apps\one.exe`}}
	second := &conf.Config{IncludedApps: []string{`C:\Apps\two.exe`}}
	disabled := &conf.Config{IncludedApps: first.IncludedApps, DisabledApps: first.IncludedApps}
	running := first
	blocks, permits := &firewall.AppVPNRules{}, &firewall.AppVPNRules{}
	failed := errors.New("apply failed")
	for _, next := range []*conf.Config{second, second, disabled, first} {
		old, oldBlocks, oldPermits := running, blocks, permits
		var order []uint64
		install := func(paths []string, luid uint64) (*firewall.AppVPNRules, error) {
			if !slices.Equal(paths, next.ActiveApps()) {
				t.Fatal("wrong selection")
			}
			order = append(order, luid)
			if len(paths) == 0 {
				return nil, nil
			}
			return &firewall.AppVPNRules{}, nil
		}
		var applied []*conf.Config
		apply := func(cfg *conf.Config) error {
			if blocks != oldBlocks || permits != oldPermits || running != old || !slices.Equal(order, []uint64{0, 7}) {
				t.Fatal("old protection replaced too early")
			}
			applied = append(applied, cfg)
			if cfg == second && failed != nil {
				return failed
			}
			return nil
		}
		err, rollback := replaceAppRules(&running, next, &blocks, &permits, 7, install, apply)
		if rollback != nil {
			t.Fatal(rollback)
		}
		if failed != nil {
			if !errors.Is(err, failed) || !slices.Equal(applied, []*conf.Config{next, old}) || running != old || blocks != oldBlocks || permits != oldPermits {
				t.Fatal("rollback lost old selection")
			}
			failed = nil
			continue
		}
		if err != nil || running != next || !slices.Equal(applied, []*conf.Config{next}) || blocks == oldBlocks || permits == oldPermits || (blocks == nil) != (next == disabled) || (permits == nil) != (next == disabled) {
			t.Fatal("selection change failed")
		}
	}
}

func TestExcludedUDPUplinkChange(t *testing.T) {
	synctest.Test(t, testExcludedUDPUplinkChange)
}

func testExcludedUDPUplinkChange(t *testing.T) {
	// Identical addresses avoid driver I/O and exercise adapter replacement
	// even when the new network has the same IPv4 configuration.
	d := appSplit{active: true, excluded: []string{`C:\Apps\example.exe`}}
	var calls [][2]uint64
	install := func(paths []string, luid4, luid6 uint64) (*firewall.AppVPNRules, error) {
		if !slices.Equal(paths, d.excluded) || d.udpRules != nil {
			t.Fatal("wrong selection or previous rules still active")
		}
		calls = append(calls, [2]uint64{luid4, luid6})
		if luid4 == 2 && len(calls) == 2 {
			return nil, errors.New("policy rejected")
		}
		if luid4 == 3 {
			return nil, firewall.ErrUDPPolicyUnsupported
		}
		return &firewall.AppVPNRules{}, nil
	}
	refresh := func(id, id6 winipcfg.LUID, wantRules bool) {
		t.Helper()
		if err := d.refreshExclusions(d.last, id, id6, install); err != nil {
			t.Fatal(err)
		}
		if (d.udpRules != nil) != wantRules || !d.active {
			t.Fatalf("unexpected fallback on uplink %d/%d", id, id6)
		}
	}
	refresh(1, 10, true)
	refresh(1, 10, true)
	refresh(2, 10, false)
	time.Sleep(time.Second)
	refresh(2, 10, false)
	time.Sleep(time.Second)
	refresh(2, 10, true)
	time.Sleep(time.Minute)
	refresh(2, 10, true)
	refresh(3, 20, false)
	time.Sleep(time.Hour)
	refresh(3, 20, false)
	refresh(4, 20, true)
	refresh(4, 21, true)
	refresh(4, 21, true)
	want := [][2]uint64{{1, 10}, {2, 10}, {2, 10}, {3, 20}, {4, 20}, {4, 21}}
	if !slices.Equal(calls, want) {
		t.Fatalf("policy installations: %v", calls)
	}
	d.active = false
	if err := d.suspend(); err != nil || d.udpRules != nil || d.udpUplink != 0 || d.udpUplink6 != 0 {
		t.Fatal("suspend must forget the uplinks and release the rules")
	}
	d.active = true
	refresh(4, 21, true)
	if len(calls) != len(want)+1 {
		t.Fatal("missing reinstall after reconnect")
	}
}
