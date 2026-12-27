//go:build windows

package uiwails

import (
	"testing"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
)

func TestPanelRouteFollowsVerifiedProfile(t *testing.T) {
	client, err := kaskad.New("https://panel.example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	host := &dashboardHost{
		sessionState: sessionState{
			client:   client,
			own:      kaskad.Config{ID: 1, Gateway: "10.80.0.1"},
			settings: kaskad.Settings{OwnTunnelName: "Panel", OwnTunnelKey: "original"},
		},
		tunnelInventory: tunnelInventory{
			tunnelKeys:   map[string]string{"panel": "replacement"},
			tunnelStates: make(map[string]manager.TunnelState),
		},
	}
	host.recordTunnelChange("panel", manager.TunnelStarted, nil)
	if client.UsingTunnel() {
		t.Fatal("same name with a different key enabled the panel route")
	}
	host.tunnelKeys["panel"] = "original"
	host.syncPanelRouteLocked()
	if !client.UsingTunnel() {
		t.Fatal("verified profile did not enable the panel route")
	}
	host.recordTunnelChange("Panel", manager.TunnelStopping, nil)
	if client.UsingTunnel() {
		t.Fatal("panel route survived a disconnect notification")
	}
	host.recordTunnelChange("Panel", manager.TunnelStarted, nil)
	host.invalidateTunnelKeys()
	if client.UsingTunnel() {
		t.Fatal("panel route survived key invalidation")
	}
}

func TestPanelRouteChangesOnlyOnStateUpdates(t *testing.T) {
	client, err := kaskad.New("https://panel.example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	host := &dashboardHost{
		sessionState: sessionState{
			client:   client,
			own:      kaskad.Config{ID: 1, Gateway: "10.80.0.1"},
			settings: kaskad.Settings{OwnTunnelName: "Panel", OwnTunnelKey: "original"},
		},
		tunnelInventory: tunnelInventory{
			tunnelKeys:   map[string]string{"panel": "original"},
			tunnelStates: map[string]manager.TunnelState{"panel": manager.TunnelStarted},
		},
	}
	host.snapshot()
	if client.UsingTunnel() {
		t.Fatal("snapshot changed the panel route")
	}
	host.recordTunnelChange("Panel", manager.TunnelStarted, nil)
	if !client.UsingTunnel() {
		t.Fatal("tunnel state update did not enable the panel route")
	}
	host.setPanelClientLocked(nil)
	if client.UsingTunnel() || host.panelRouteUp {
		t.Fatal("detaching the panel session kept the in-tunnel route")
	}
}

func TestPanelRouteFollowsOwnProfileAcrossPrimaryChanges(t *testing.T) {
	client, err := kaskad.New("https://panel.example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	host := &dashboardHost{
		sessionState: sessionState{
			client: client,
			own:    kaskad.Config{ID: 1, Gateway: "10.80.0.1"},
			settings: kaskad.Settings{
				OwnTunnelName: "Panel", OwnTunnelKey: "original",
				MainTunnelSource: "local", MainTunnelName: "other", MainTunnelKey: "other-key",
			},
		},
		tunnelInventory: tunnelInventory{
			tunnelKeys:   map[string]string{"panel": "original", "other": "other-key"},
			tunnelStates: map[string]manager.TunnelState{"panel": manager.TunnelStarted, "other": manager.TunnelStarted},
		},
	}
	host.syncPanelRouteLocked()
	if !client.UsingTunnel() {
		t.Fatal("primary selection change disabled the running panel route")
	}
	state := host.snapshot()
	if state.Mode != "local" || state.PanelRoute != "tunnel" {
		t.Fatalf("mode=%q panelRoute=%q, want local/tunnel", state.Mode, state.PanelRoute)
	}
}
