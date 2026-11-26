package conf

import (
	"net"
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
	packed, err := packAppExclusions(text, cfg.ExcludedApps)
	if err != nil {
		t.Fatal(err)
	}
	payload, apps, err := unpackAppExclusions(string(packed))
	if err != nil || payload != text || !slices.Equal(apps, cfg.ExcludedApps) {
		t.Fatalf("metadata round trip failed: %v", err)
	}
	packed, err = packAppExclusions(text, nil)
	if err != nil || string(packed) != text {
		t.Fatal("empty lists must not change stored profiles")
	}
	if _, _, err := unpackAppExclusions(appExclusionsPrefix + "not JSON\n" + text); err == nil {
		t.Fatal("invalid metadata was accepted")
	}
}

func TestValidateAppExclusions(t *testing.T) {
	cfg := Config{
		Interface:    Interface{Addresses: []IPCidr{{IP: net.IPv4(10, 99, 0, 2), Cidr: 32}}},
		Peers:        []Peer{{AllowedIPs: []IPCidr{{IP: net.IPv4zero, Cidr: 0}}}},
		ExcludedApps: []string{`C:\Example\app.exe`},
	}
	if err := cfg.ValidateAppExclusions(); err != nil {
		t.Fatalf("valid split configuration rejected: %v", err)
	}
	cfg.Peers[0].AllowedIPs[0].Cidr = 1
	if err := cfg.ValidateAppExclusions(); err == nil {
		t.Fatal("configuration without the IPv4 default was accepted")
	}
	cfg.Peers[0].AllowedIPs[0].Cidr = 0
	cfg.ExcludedApps[0] = `\\example\share\app.exe`
	if err := cfg.ValidateAppExclusions(); err == nil {
		t.Fatal("network executable was accepted")
	}
}
