//go:build windows

package uiwails

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
)

func TestSubnetApplyAbortsWhenConfirmedStateChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*dashboardHost)
	}{
		{"selection", func(host *dashboardHost) {
			host.subnets.Toggle(host.subnets.Rows[0])
		}},
		{"profile", func(host *dashboardHost) {
			next := *host.profile
			next.AllowedIPs = []string{"192.168.0.0/16"}
			host.profile = &next
		}},
		{"account", func(host *dashboardHost) {
			host.own.ID = 8
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()
			original := http.DefaultTransport
			http.DefaultTransport = server.Client().Transport
			defer func() { http.DefaultTransport = original }()

			client, err := kaskad.New(server.URL, "session")
			if err != nil {
				t.Fatal(err)
			}
			host := &dashboardHost{
				sessionState: sessionState{
					client: client,
					settings: kaskad.Settings{
						Server: client.Server(), Email: "user@example.org",
						OwnConfig:     kaskad.Config{ID: 7, Gateway: "10.80.0.1"},
						OwnTunnelName: "Panel", OwnTunnelKey: "panel-key",
						MainTunnelSource: "panel",
					},
					own: kaskad.Config{ID: 7, Gateway: "10.80.0.1"},
				},
				primaryView: primaryView{
					profile:    &dashboard.Profile{SinglePeer: true, Addresses: []string{"10.80.0.5"}, AllowedIPs: []string{"10.0.0.0/8"}},
					local:      &manager.Tunnel{Name: "Panel"},
					localState: manager.TunnelStarted,
				},
				isAdmin: true,
				tunnelInventory: tunnelInventory{
					tunnelKeys:   map[string]string{"Panel": "panel-key"},
					tunnelStates: map[string]manager.TunnelState{"Panel": manager.TunnelStarted},
				},
				subnetState:   subnetState{subnetsLoaded: true},
				advancedState: advancedState{driverChecked: time.Now()},
			}
			host.subnets.Refresh([]kaskad.Subnet{
				{ID: 1, Name: "office", Routes: "10.1.0.0/24", Enabled: true},
				{ID: 2, Name: "lab", Routes: "10.2.0.0/24", Enabled: false},
			})
			host.subnets.Toggle(host.subnets.Rows[1])
			host.questionDialog = func(string, string, string, string) bool {
				host.mu.Lock()
				tc.change(host)
				host.mu.Unlock()
				return true
			}

			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/subnets/apply", strings.NewReader(`{"restart":false}`))
			host.handleSubnetApply(w, r)
			if requests.Load() != 0 {
				t.Fatalf("state change during confirmation still sent %d request(s)", requests.Load())
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			if host.busy != "" {
				t.Fatalf("busy stayed %q after aborting", host.busy)
			}
			if !host.subnets.Dirty() {
				t.Fatal("aborted apply lost the pending subnet selection")
			}
		})
	}
}

func TestSubnetConfirmationIgnoresTrafficOnly(t *testing.T) {
	client, err := kaskad.New("https://panel.invalid", "session")
	if err != nil {
		t.Fatal(err)
	}
	own := kaskad.Config{ID: 7, Gateway: "10.0.0.1", Enabled: true}
	profile := dashboard.Profile{SinglePeer: true}
	settings := kaskad.Settings{MainTunnelSource: "panel", OwnTunnelKey: "key", OwnTunnelName: "Panel"}
	host := &dashboardHost{
		sessionState: sessionState{client: client, own: own, settings: settings},
		subnetState:  subnetState{subnetsLoaded: true},
		primaryView:  primaryView{profile: &profile, local: &manager.Tunnel{Name: "Panel"}},
	}
	valid := func() bool {
		return host.sameSubnetApplyStateLocked(client, own, profile, settings, "key", "Panel", nil)
	}
	host.own.RX, host.own.TX, host.own.Handshake = 100, 200, 300
	host.own.RemoteIP = "192.0.2.1"
	if !valid() {
		t.Fatal("traffic update cancelled confirmation")
	}
	host.own.Gateway = "10.0.0.2"
	if valid() {
		t.Fatal("gateway change accepted")
	}
	host.own = own
	host.own.Socks = true
	if valid() {
		t.Fatal("proxy change accepted")
	}
}

func TestSubnetRetryVisibleUntilConnected(t *testing.T) {
	client, err := kaskad.New("https://panel.invalid", "session")
	if err != nil {
		t.Fatal(err)
	}
	host := &dashboardHost{
		isAdmin: true, subnetState: subnetState{subnetsLoaded: true},
		sessionState: sessionState{client: client, own: kaskad.Config{ID: 7},
			settings: kaskad.Settings{MainTunnelSource: "panel", OwnTunnelKey: "key", OwnTunnelName: "Panel"},
		},
		primaryView:     primaryView{profile: &dashboard.Profile{SinglePeer: true}, local: &manager.Tunnel{Name: "Panel"}},
		tunnelInventory: tunnelInventory{tunnelStates: make(map[string]manager.TunnelState)},
		advancedState:   advancedState{driverChecked: time.Now()},
	}
	host.subnetsPending, host.subnetReconnectPending = dashboard.SubnetApplyOutcome(true, true, true, errors.New("start failed"))
	host.subnetsErr = subnetLocalApplyError()
	if s := host.snapshot().Subnets; !s.Dirty || !s.CanApply || s.Error == nil {
		t.Fatalf("missing reconnect action: %+v", s)
	}
	host.busy = opSubnets
	if host.snapshot().Subnets.CanApply {
		t.Fatal("duplicate retry enabled while busy")
	}
	host.busy = ""
	host.recordTunnelChange("Panel", manager.TunnelStarted, nil)
	if s := host.snapshot().Subnets; s.Dirty || s.CanApply || s.Error != nil {
		t.Fatalf("retry still visible after reconnect: %+v", s)
	}
}

func TestSubnetOwnershipSurvivesFailedFinalSave(t *testing.T) {
	const prefix = "192.0.2.0/24"
	profile := dashboard.Profile{SinglePeer: true, AllowedIPs: []string{"10.0.0.0/8", prefix}, SharedSubnets: []string{prefix}}
	host := &dashboardHost{}
	staged := kaskad.Settings{PendingSubnetRoutes: &kaskad.SubnetRouteUpdate{
		ConfigID: 7, Key: "key", Routes: profile.AllowedIPs, Shared: profile.SharedSubnets, Owned: []string{prefix},
	}}
	var disk []byte
	save := func(s kaskad.Settings) error {
		var err error
		disk, err = json.Marshal(s)
		return err
	}
	fail := func(kaskad.Settings) error { return errors.New("registry unavailable") }
	if host.saveSubnetSettingsLocked(staged, fail) == nil || host.subnetApplyPendingLocked() {
		t.Fatal("failed preparation changed settings")
	}
	if err := host.saveSubnetSettingsLocked(staged, save); err != nil {
		t.Fatal(err)
	}
	next := recoverSubnetOwnership(host.settings, profile, 7, "key")
	if host.saveSubnetSettingsLocked(next, fail) == nil || !host.subnetApplyPendingLocked() || host.subnetReconnectPending {
		t.Fatal("failed final save must leave a settings retry only")
	}
	var restored kaskad.Settings
	if err := json.Unmarshal(disk, &restored); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id      int
		key     string
		profile dashboard.Profile
	}{
		{8, "key", profile}, {7, "other", profile}, {7, "key", dashboard.Profile{SinglePeer: true}},
	} {
		if got := recoverSubnetOwnership(restored, tc.profile, tc.id, tc.key); len(got.SubnetManagedRoutes) != 0 {
			t.Fatal("adopted ownership for a different profile or failed write")
		}
	}
	next = recoverSubnetOwnership(restored, profile, 7, "key")
	if next.SubnetRouteConfigID != 7 || next.PendingSubnetRoutes != nil {
		t.Fatal("ownership was not recovered")
	}
	routes, _, err := kaskad.ReconcileSubnetRoutes(profile.AllowedIPs, next.SubnetManagedRoutes, nil, nil)
	if err != nil || !slices.Equal(routes, []string{"10.0.0.0/8"}) {
		t.Fatalf("after disabling subnet: routes=%v err=%v", routes, err)
	}
}
