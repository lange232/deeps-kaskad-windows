package conf

import (
	"encoding/json"
	"net"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAppExclusionsMetadata(t *testing.T) {
	cfg := Config{Name: "excluded-apps", ExcludedApps: []string{`C:\Program Files\Example\app.exe`, `C:\Apps\браузер.exe`}}
	text := cfg.ToWgQuick()
	if strings.Contains(text, appExclusionsPrefix) || strings.Contains(text, cfg.ExcludedApps[0]) {
		t.Fatal("standard export must not include local app paths")
	}
	for _, state := range []struct {
		vpnOnly, disabled bool
		off               []string
	}{{false, false, nil}, {true, false, nil}, {false, true, nil}, {true, true, nil},
		{true, false, []string{cfg.ExcludedApps[1]}}, {false, false, []string{cfg.ExcludedApps[1]}}} {
		vpnOnly, disabled, off := state.vpnOnly, state.disabled, state.off
		packed, err := packAppSelection(text, cfg.ExcludedApps, off, vpnOnly, disabled)
		if err != nil {
			t.Fatal(err)
		}
		payload, apps, gotOff, gotVPNOnly, gotDisabled, err := unpackAppSelection(string(packed))
		if err != nil || payload != text || !slices.Equal(apps, cfg.ExcludedApps) || !slices.Equal(gotOff, off) || gotVPNOnly != vpnOnly || gotDisabled != disabled {
			t.Fatalf("metadata round trip failed for %+v: %v", state, err)
		}
		header, _, _ := strings.Cut(string(packed), "\n")
		var oldApps []string
		err = json.Unmarshal([]byte(strings.TrimPrefix(header, appExclusionsPrefix)), &oldApps)
		if (err != nil) != (vpnOnly || disabled || len(off) != 0) {
			t.Fatalf("old decoder must reject new policy, %+v: %v", state, err)
		}
	}
	packed, err := packAppSelection(text, nil, nil, false, false)
	if err != nil || string(packed) != text {
		t.Fatal("empty lists must not change stored profiles")
	}
	for _, disabled := range []bool{false, true} {
		packed, err = packAppSelection(text, nil, nil, true, disabled)
		if err != nil {
			t.Fatal(err)
		}
		payload, apps, _, vpnOnly, gotDisabled, err := unpackAppSelection(string(packed))
		if err != nil || payload != text || len(apps) != 0 || !vpnOnly || gotDisabled != disabled {
			t.Fatalf("empty VPN-only selection lost: apps=%v vpnOnly=%v disabled=%v err=%v", apps, vpnOnly, gotDisabled, err)
		}
	}
	for _, invalid := range []string{"not JSON", `{"vpnApps":[]}`, `{"unknown":["app.exe"]}`} {
		if _, _, _, _, _, err := unpackAppSelection(appExclusionsPrefix + invalid + "\n" + text); err == nil {
			t.Fatalf("invalid metadata was accepted: %s", invalid)
		}
	}
}

func TestActiveApps(t *testing.T) {
	cfg := Config{
		IncludedApps: []string{`C:\Apps\one.exe`, `C:\Apps\two.exe`},
		DisabledApps: []string{`c:\apps\TWO.exe`},
	}
	if active := cfg.ActiveApps(); len(active) != 1 || active[0] != cfg.IncludedApps[0] {
		t.Fatalf("unexpected active applications: %v", active)
	}
	if cfg.AppEnabled(cfg.IncludedApps[1]) || !cfg.AppEnabled(cfg.IncludedApps[0]) {
		t.Fatal("application switch state is wrong")
	}
	cfg.SetAppEnabled(`c:\apps\two.exe`, true)
	if !slices.Equal(cfg.DisabledApps, []string{}) {
		t.Fatalf("re-enabled application stayed disabled: %v", cfg.DisabledApps)
	}
	cfg.SetAppEnabled(cfg.IncludedApps[0], false)
	cfg.SetAppEnabled(cfg.IncludedApps[0], false)
	if active := cfg.ActiveApps(); len(active) != 1 || active[0] != cfg.IncludedApps[1] {
		t.Fatalf("disabling did not take effect once: %v", active)
	}
}

func TestVPNOnlyRoutingDisabled(t *testing.T) {
	cfg := Config{IncludedApps: []string{`C:\Apps\one.exe`}}
	if !cfg.VPNOnlyRouting() {
		t.Fatal("enabled VPN-only policy is not active")
	}
	cfg.AppRoutingDisabled = true
	if cfg.VPNOnlyRouting() {
		t.Fatal("disabled policy must use ordinary profile routing")
	}
	if len(cfg.IncludedApps) != 1 {
		t.Fatal("disabling routing must preserve the application list")
	}
	cfg.AppRoutingDisabled = false
	cfg.DisabledApps = append(cfg.DisabledApps, cfg.IncludedApps[0])
	if !cfg.VPNOnlyRouting() {
		t.Fatal("switching off every app must not turn on the full-tunnel policy")
	}
	cfg.SetAppSelection(nil, true)
	if !cfg.VPNOnlyRouting() || len(cfg.ActiveApps()) != 0 {
		t.Fatal("removing the last app must keep VPN-only routing with an empty list")
	}
}

func TestValidateAppExclusions(t *testing.T) {
	cfg := Config{
		Interface:    Interface{Addresses: []IPCidr{{IP: net.IPv4(10, 99, 0, 2), Cidr: 32}}},
		Peers:        []Peer{{AllowedIPs: []IPCidr{{IP: net.IPv4zero, Cidr: 0}}}},
		ExcludedApps: []string{`C:\Example\app.exe`},
	}
	if err := cfg.ValidateAppSelection(); err != nil {
		t.Fatalf("valid split configuration rejected: %v", err)
	}
	cfg.Peers[0].AllowedIPs[0].Cidr = 1
	if err := cfg.ValidateAppSelection(); err == nil {
		t.Fatal("configuration without the IPv4 default was accepted")
	}
	cfg.AppRoutingDisabled = true
	if err := cfg.ValidateAppSelection(); err != nil {
		t.Fatalf("disabled app routing should not restrict routes: %v", err)
	}
	cfg.AppRoutingDisabled = false
	cfg.Peers[0].AllowedIPs[0].Cidr = 0
	cfg.ExcludedApps = []string{`\\example\share\app.exe`}
	if err := cfg.ValidateAppSelection(); err == nil {
		t.Fatal("network executable was accepted")
	}

	cfg.IncludedApps = []string{`C:\Example\app.exe`}
	if err := cfg.ValidateAppSelection(); err == nil {
		t.Fatal("conflicting app routing modes were accepted")
	}
	cfg.SetAppSelection(cfg.IncludedApps, true)
	if runtime.GOARCH == "amd64" {
		if err := cfg.ValidateAppSelection(); err != nil {
			t.Fatalf("valid VPN-only configuration rejected: %v", err)
		}
		cfg.Interface.Addresses = append(cfg.Interface.Addresses, IPCidr{IP: net.ParseIP("fd00::2"), Cidr: 128})
		if err := cfg.ValidateAppSelection(); err == nil {
			t.Fatal("VPN-only configuration without the IPv6 default was accepted")
		}
		cfg.Peers[0].AllowedIPs = append(cfg.Peers[0].AllowedIPs, IPCidr{IP: net.IPv6zero})
		if err := cfg.ValidateAppSelection(); err != nil {
			t.Fatalf("valid dual-stack VPN-only configuration rejected: %v", err)
		}
	}
}
