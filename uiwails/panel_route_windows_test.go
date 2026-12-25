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
		client:       client,
		own:          kaskad.Config{ID: 1, Gateway: "10.80.0.1"},
		settings:     kaskad.Settings{OwnTunnelName: "Panel", OwnTunnelKey: "original"},
		tunnelKeys:   map[string]string{"panel": "replacement"},
		tunnelStates: make(map[string]manager.TunnelState),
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
