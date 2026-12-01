package ui

import (
	"context"
	"testing"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/provision"
)

func TestLocalProfileRequiresVerifiedKey(t *testing.T) {
	profiles := provision.Profiles{
		Tunnels: []manager.Tunnel{{Name: "panel"}, {Name: "Renamed"}},
		Keys:    map[string]string{"panel": "other-key", "Renamed": "verified-key"},
	}
	cfg := kaskad.Config{ID: 42}
	settings := kaskad.Settings{OwnConfig: cfg, OwnTunnelName: "panel"}
	local, _, err := profiles.Resolve(context.Background(), nil, cfg, settings, nil, false)
	if err != nil || local != nil {
		t.Fatalf("an offline name match alone must not bind a tunnel: %v, %v", local, err)
	}

	settings.OwnTunnelKey = "verified-key"
	local, key, err := profiles.Resolve(context.Background(), nil, cfg, settings, nil, false)
	if err != nil || local == nil || local.Name != "Renamed" || key != settings.OwnTunnelKey {
		t.Fatalf("the verified key must find the renamed tunnel: %v, %q, %v", local, key, err)
	}
}

func TestOwnProfileUsingRecoveredConfigID(t *testing.T) {
	p := kaskadPage{
		account:  kaskad.Account{Configs: []kaskad.Config{{ID: 23}, {ID: 42, Enabled: true}}},
		settings: kaskad.Settings{DeviceID: "this-device", OwnConfig: kaskad.Config{ID: 42}},
	}
	if cfg := p.ownConfig(); cfg.ID != 42 || !cfg.Enabled {
		t.Fatalf("expected the recovered configuration, got %+v", cfg)
	}
}
