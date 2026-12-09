package kaskad

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestParseCIDRList(t *testing.T) {
	got, err := ParseCIDRList("AllowedIPs = 185.60.112.0/22, 37.244.0.0/16, 24.105.32.0/19, 137.221.104.0/21")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"24.105.32.0/19", "37.244.0.0/16", "137.221.104.0/21", "185.60.112.0/22"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	got, err = ParseCIDRList("# office\nAllowedIPs=10.0.0.0/24,10.0.1.0/24\n1.2.3.4\n")
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"1.2.3.4/32", "10.0.0.0/23"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	if got, err := ParseCIDRList("  \r\n# only comments\n"); err != nil || len(got) != 0 {
		t.Fatalf("empty list: %v, %v", got, err)
	}
	for _, bad := range []string{"AllowedIPs = 2001:db8::/32", "AllowedIPs = 0.0.0.0/0", "AllowedIPs = nonsense"} {
		if _, err := ParseCIDRList(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestNormalizeCIDRs(t *testing.T) {
	tests := []struct {
		name   string
		input  []string
		want   []string
		reject bool
	}{
		{name: "siblings merge", input: []string{"10.0.0.0/25", "10.0.0.128/25"}, want: []string{"10.0.0.0/24"}},
		{name: "overlap keeps the wider", input: []string{"10.0.0.0/24", "10.0.0.0/25"}, want: []string{"10.0.0.0/24"}},
		{name: "duplicates collapse", input: []string{"192.0.2.0/24", "192.0.2.0/24"}, want: []string{"192.0.2.0/24"}},
		{name: "host bits are masked", input: []string{"10.1.2.3/24"}, want: []string{"10.1.2.0/24"}},
		{name: "adjacency merges", input: []string{"10.0.0.0/24", "10.0.1.0/24"}, want: []string{"10.0.0.0/23"}},
		{name: "adjacent but not a single block", input: []string{"104.16.0.0/13", "104.24.0.0/14"}, want: []string{"104.16.0.0/13", "104.24.0.0/14"}},
		{name: "default route rejected", input: []string{"0.0.0.0/0"}, reject: true},
		{name: "default route via halves rejected", input: []string{"0.0.0.0/1", "128.0.0.0/1"}, reject: true},
		{name: "ipv6 rejected", input: []string{"2001:db8::/32"}, reject: true},
		{name: "ipv6 default rejected", input: []string{"::/0"}, reject: true},
		{name: "garbage rejected", input: []string{"not-a-cidr"}, reject: true},
		{name: "bad length rejected", input: []string{"10.0.0.0/33"}, reject: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeCIDRs(test.input)
			if test.reject {
				if err == nil {
					t.Fatalf("expected an error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestNormalizeCIDRsLimit(t *testing.T) {
	var values []string
	for i := 0; i <= MaxRoutePrefixes; i++ {
		// Even host addresses keep a one-address gap between prefixes, so
		// these /32 entries never collapse into larger blocks.
		values = append(values, fmt.Sprintf("10.0.%d.%d/32", i>>7, (i&0x7f)<<1))
	}
	if _, err := NormalizeCIDRs(values); err == nil || !strings.Contains(err.Error(), "route prefixes") {
		t.Fatalf("expected the prefix limit error, got %v", err)
	}
}

func TestSharedAppRoutesIgnoreFullTunnelAndUncheckedRoutes(t *testing.T) {
	selection := RouteSelection{Custom: []NamedRoute{
		{CIDRs: []string{"10.80.0.1/32"}, ShareApps: true},
		{CIDRs: []string{"10.80.0.2/32"}, ShareApps: true, Disabled: true},
		{CIDRs: []string{"10.80.0.3/32"}},
	}}
	for _, split := range []bool{false, true} {
		selection.Split = split
		got, err := selection.SharedAppRoutes()
		if err != nil || !slices.Equal(got, []string{"10.80.0.1/32"}) {
			t.Fatalf("split=%t: shared app routes = %v, %v", split, got, err)
		}
	}
}

func TestRouteSelectionAllowedIPs(t *testing.T) {
	presets := []RoutePreset{
		{ID: "telegram", CIDRs: []string{"91.105.192.0/23"}},
		{ID: "cloudflare", CIDRs: []string{"104.16.0.0/13", "104.24.0.0/14"}},
		{ID: "claude", CIDRs: []string{"160.79.104.0/23"}},
	}
	selection := RouteSelection{
		Split:   true,
		Presets: []string{"telegram", "cloudflare"},
		Custom:  []NamedRoute{{Name: "Office", CIDRs: []string{"10.0.0.0/24"}}},
	}
	got, err := selection.AllowedIPs(presets)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.0/24", "91.105.192.0/23", "104.16.0.0/13", "104.24.0.0/14"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, cidr := range got {
		if cidr == "0.0.0.0/0" {
			t.Fatal("the default route leaked into the selection")
		}
	}
}

func TestTunnelGateway(t *testing.T) {
	tests := map[string]string{
		"10.80.0.5":   "10.80.0.1",
		"10.80.0.200": "10.80.0.1",
		"192.168.7.9": "192.168.7.1",
		"":            "",
		"not-an-ip":   "",
		"2001:db8::1": "",
	}
	for address, want := range tests {
		if got := TunnelGateway(address); got != want {
			t.Errorf("TunnelGateway(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestRoutesAreFull(t *testing.T) {
	if !RoutesAreFull([]string{"0.0.0.0/0", "::/0"}) {
		t.Fatal("0.0.0.0/0 must be full")
	}
	if !RoutesAreFull([]string{"0.0.0.0/1", "128.0.0.0/1"}) {
		t.Fatal("the route halves must be full")
	}
	if RoutesAreFull([]string{"10.0.0.0/8"}) {
		t.Fatal("split routes are not full")
	}
}

func TestOriginalRoutes(t *testing.T) {
	stored := []string{"0.0.0.0/0"}
	if got := OriginalRoutes(stored, []string{"10.0.0.0/8"}); !slices.Equal(got, stored) {
		t.Fatalf("stored routes must win: %v", got)
	}
	full := []string{"0.0.0.0/0"}
	if got := OriginalRoutes(nil, full); !slices.Equal(got, full) {
		t.Fatalf("a full profile is a valid original: %v", got)
	}
	if got := OriginalRoutes(nil, []string{"10.0.0.0/8"}); got != nil {
		t.Fatalf("a split profile is not the original: %v", got)
	}
}

func TestRouteSelectionDisabled(t *testing.T) {
	selection := RouteSelection{Custom: []NamedRoute{
		{Name: "on", CIDRs: []string{"10.0.0.0/24"}},
		{Name: "off", Disabled: true, CIDRs: []string{"10.1.0.0/24"}},
	}}
	routes, err := selection.AllowedIPs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(routes, []string{"10.0.0.0/24"}) {
		t.Fatalf("got %v", routes)
	}
	allOff := RouteSelection{Custom: []NamedRoute{{Name: "off", Disabled: true, CIDRs: []string{"10.1.0.0/24"}}}}
	if _, err := allOff.AllowedIPs(nil); !errors.Is(err, ErrNoRoutes) {
		t.Fatalf("expected the empty selection error, got %v", err)
	}
}

func TestRoutePresetSwitchSurvivesSaving(t *testing.T) {
	presets := []RoutePreset{{ID: "chat", CIDRs: []string{"192.0.2.0/24"}}}
	selection := RouteSelection{Split: true, Presets: []string{"chat"},
		Custom: []NamedRoute{{Name: "office", CIDRs: []string{"198.51.100.0/24"}}}}
	selection.TogglePreset("chat")
	data, err := json.Marshal(selection)
	if err != nil {
		t.Fatal(err)
	}
	var restored RouteSelection
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	routes, err := restored.AllowedIPsWith(nil, []string{"203.0.113.1/32"})
	if err != nil || !slices.Equal(routes, []string{"198.51.100.0/24", "203.0.113.1/32"}) ||
		!slices.Equal(restored.ConfiguredPresets(), []string{"chat"}) {
		t.Fatalf("a disabled preset should remain visible but should not add routes: %v, %v, %+v", routes, err, restored)
	}
	restored.TogglePreset("chat")
	routes, err = restored.AllowedIPs(presets)
	if err != nil || !slices.Equal(routes, []string{"192.0.2.0/24", "198.51.100.0/24"}) || len(restored.DisabledPresets) != 0 {
		t.Fatalf("the restored preset should be switchable on again: %v, %v, %+v", routes, err, restored)
	}
}

func TestHiddenPresetsStayConfiguredButUnrouted(t *testing.T) {
	presets := []RoutePreset{
		{ID: "chat", CIDRs: []string{"192.0.2.0/24"}},
		{ID: "home", CIDRs: []string{"198.51.100.0/24"}},
	}
	selection := RouteSelection{Split: true, Presets: []string{"chat"}, DisabledPresets: []string{"home"}}

	hidden := selection.WithVisiblePresets([]string{"home"})
	if !slices.Equal(hidden.VisiblePresets(), []string{"home"}) ||
		!slices.Equal(hidden.HiddenPresets, []string{"chat"}) ||
		slices.Contains(hidden.Presets, "chat") {
		t.Fatalf("hidden selection = %+v", hidden)
	}
	if _, err := hidden.AllowedIPs(presets); !errors.Is(err, ErrNoRoutes) {
		t.Fatalf("a hidden preset must not contribute routes: %v", err)
	}

	restored := hidden.WithVisiblePresets([]string{"chat", "home"})
	if !slices.Equal(restored.VisiblePresets(), []string{"chat", "home"}) ||
		!slices.Equal(restored.DisabledPresets, []string{"chat", "home"}) ||
		len(restored.Presets) != 0 || len(restored.HiddenPresets) != 0 {
		t.Fatalf("a restored preset must start switched off: %+v", restored)
	}
	restored.TogglePreset("chat")
	routes, err := restored.AllowedIPs(presets)
	if err != nil || !slices.Equal(routes, []string{"192.0.2.0/24"}) {
		t.Fatalf("routes after switching back on = %v, %v", routes, err)
	}
}

func TestRouteSelectionRequired(t *testing.T) {
	presets := []RoutePreset{{ID: "telegram", CIDRs: []string{"91.105.192.0/23"}}}
	selection := RouteSelection{Split: true, Presets: []string{"telegram"}}
	routes, err := selection.AllowedIPsWith(presets, []string{"10.80.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(routes, []string{"10.80.0.1/32", "91.105.192.0/23"}) {
		t.Fatalf("got %v", routes)
	}
}

func TestRouteSelectionErrors(t *testing.T) {
	presets := []RoutePreset{{ID: "telegram", CIDRs: []string{"91.105.192.0/23"}}}
	missing := RouteSelection{Split: true, Presets: []string{"telegram", "gone"}}
	if got := missing.MissingPresets(presets); !slices.Equal(got, []string{"gone"}) {
		t.Fatalf("the editor should keep the unavailable preset visible, got %v", got)
	}
	if _, err := missing.AllowedIPs(presets); err == nil ||
		!strings.Contains(err.Error(), "no longer available") {
		t.Fatalf("expected the unknown preset error, got %v", err)
	}
	if _, err := (RouteSelection{Split: true}).AllowedIPs(presets); !errors.Is(err, ErrNoRoutes) {
		t.Fatalf("expected the empty selection error, got %v", err)
	}
	selection := RouteSelection{Custom: []NamedRoute{{Name: "bad", CIDRs: []string{"0.0.0.0/0"}}}}
	if _, err := selection.AllowedIPs(presets); err == nil {
		t.Fatal("expected the default route rejection")
	}
}

func TestProxyPrefix(t *testing.T) {
	tests := []struct {
		name      string
		config    Config
		addresses []string
		want      string
	}{
		{"disabled", Config{Gateway: "10.80.0.1"}, []string{"10.80.0.7"}, ""},
		{"gateway", Config{Socks: true, Gateway: "10.80.0.1"}, nil, "10.80.0.1/32"},
		{"derived from the tunnel address", Config{Socks: true}, []string{"10.90.5.7"}, "10.90.5.1/32"},
		{"no address", Config{Socks: true}, nil, ""},
		{"ipv6 gateway", Config{Socks: true, Gateway: "fd00::1"}, []string{"10.80.0.7"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.ProxyPrefix(tt.addresses); got != tt.want {
				t.Fatalf("ProxyPrefix = %q, want %q", got, tt.want)
			}
		})
	}
}
