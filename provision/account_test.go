package provision

import (
	"testing"

	"deepskaskad/windows/kaskad"
)

func TestOwnConfigForPrefersDeviceID(t *testing.T) {
	account := kaskad.Account{Configs: []kaskad.Config{
		{ID: 1, DeviceID: "other"},
		{ID: 2, DeviceID: "this-pc"},
	}}
	if got := OwnConfigFor(account, "this-pc", 1); got.ID != 2 {
		t.Fatalf("OwnConfigFor = %d, want 2", got.ID)
	}
	if got := OwnConfigFor(account, "", 1); got.ID != 1 {
		t.Fatalf("fallback OwnConfigFor = %d, want 1", got.ID)
	}
	if got := ConfigByID(account, 2); got.DeviceID != "this-pc" {
		t.Fatalf("ConfigByID = %+v", got)
	}
	if got := ConfigByID(account, 9); got.ID != 0 {
		t.Fatalf("ConfigByID missing = %+v", got)
	}
}

func TestLegacyTunnelNameIsStable(t *testing.T) {
	first := LegacyTunnelName("https://panel.example.org", 42)
	if first == "" || first != LegacyTunnelName("https://panel.example.org", 42) {
		t.Fatalf("LegacyTunnelName is not stable: %q", first)
	}
	if first == LegacyTunnelName("https://panel.example.org", 43) {
		t.Fatal("LegacyTunnelName must depend on the configuration id")
	}
}

func TestRememberDeviceResetsOnConfigurationChange(t *testing.T) {
	settings := kaskad.Settings{
		OwnConfig:           kaskad.Config{ID: 1},
		OwnTunnelName:       "old",
		OwnTunnelKey:        "key-1",
		RouteConfigID:       1,
		RouteSelection:      kaskad.RouteSelection{Split: true, Presets: []string{"office"}},
		RouteOriginalIP:     []string{"0.0.0.0/0"},
		SubnetRouteConfigID: 1,
		SubnetManagedRoutes: []string{"10.0.0.0/8"},
	}
	RememberDevice(&settings, kaskad.Config{ID: 2}, "new", "key-2")
	if settings.OwnConfig.ID != 2 || settings.OwnTunnelName != "new" || settings.OwnTunnelKey != "key-2" {
		t.Fatalf("settings = %+v", settings)
	}
	if settings.RouteConfigID != 0 || settings.RouteOriginalIP != nil || settings.RouteSelection.Split {
		t.Fatalf("route selection was not reset: %+v", settings.RouteSelection)
	}
	if settings.SubnetRouteConfigID != 0 || settings.SubnetManagedRoutes != nil {
		t.Fatalf("subnet selection was not reset: %+v", settings)
	}
}

func TestRememberDeviceKeepsSelectionForSameConfig(t *testing.T) {
	settings := kaskad.Settings{
		OwnConfig:           kaskad.Config{ID: 1},
		OwnTunnelName:       "old",
		OwnTunnelKey:        "key-1",
		RouteConfigID:       1,
		RouteSelection:      kaskad.RouteSelection{Split: true},
		RouteOriginalIP:     []string{"0.0.0.0/0"},
		SubnetRouteConfigID: 1,
		SubnetManagedRoutes: []string{"10.0.0.0/8"},
	}
	RememberDevice(&settings, kaskad.Config{ID: 1}, "", "key-1")
	if !settings.RouteSelection.Split || settings.RouteConfigID != 1 || settings.SubnetRouteConfigID != 1 {
		t.Fatalf("selection should be kept: %+v", settings)
	}
	if settings.OwnTunnelName != "old" {
		t.Fatalf("an empty resolved name must keep the previous name: %+v", settings)
	}
}

func TestRememberDeviceDetectsKeyChange(t *testing.T) {
	settings := kaskad.Settings{
		OwnConfig:     kaskad.Config{ID: 1},
		OwnTunnelKey:  "key-1",
		RouteConfigID: 1,
	}
	RememberDevice(&settings, kaskad.Config{ID: 1}, "tunnel", "key-2")
	if settings.RouteConfigID != 0 || settings.OwnTunnelKey != "key-2" {
		t.Fatalf("key change was not handled: %+v", settings)
	}
}
