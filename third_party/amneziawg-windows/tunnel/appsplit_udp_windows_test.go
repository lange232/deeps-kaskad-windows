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
	var calls []uint64
	install := func(paths []string, luid uint64) (*firewall.AppVPNRules, error) {
		if !slices.Equal(paths, d.excluded) || d.udpRules != nil {
			t.Fatal("wrong selection or previous rules still active")
		}
		calls = append(calls, luid)
		if luid == 2 && len(calls) == 2 {
			return nil, errors.New("policy rejected")
		}
		if luid == 3 {
			return nil, firewall.ErrUDPPolicyUnsupported
		}
		return &firewall.AppVPNRules{}, nil
	}
	refresh := func(id winipcfg.LUID, wantRules bool) {
		t.Helper()
		if err := d.refreshExclusions(d.last, id, install); err != nil {
			t.Fatal(err)
		}
		if (d.udpRules != nil) != wantRules || !d.active {
			t.Fatalf("unexpected fallback on uplink %d", id)
		}
	}
	refresh(1, true)
	refresh(1, true)
	refresh(2, false)
	time.Sleep(time.Second)
	refresh(2, false)
	time.Sleep(time.Second)
	refresh(2, true)
	time.Sleep(time.Minute)
	refresh(2, true)
	refresh(3, false)
	time.Sleep(time.Hour)
	refresh(3, false)
	refresh(4, true)
	if !slices.Equal(calls, []uint64{1, 2, 2, 3, 4}) {
		t.Fatalf("policy installations: %v", calls)
	}
	d.active = false
	if err := d.suspend(); err != nil || d.udpRules != nil || d.udpUplink != 0 {
		t.Fatal("suspend must forget the uplink and release the rules")
	}
	d.active = true
	refresh(4, true)
	if len(calls) != 6 {
		t.Fatal("missing reinstall after reconnect")
	}
}
