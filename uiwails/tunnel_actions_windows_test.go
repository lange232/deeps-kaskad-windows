//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
)

func TestTunnelActionDecision(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state manager.TunnelState
		start bool
		run   bool
		err   error
	}{
		{"start stopped", manager.TunnelStopped, true, true, nil},
		{"stop stopped", manager.TunnelStopped, false, false, nil},
		{"start started", manager.TunnelStarted, true, false, nil},
		{"stop started", manager.TunnelStarted, false, true, nil},
		{"start starting", manager.TunnelStarting, true, false, manager.ErrTunnelChanging},
		{"stop stopping", manager.TunnelStopping, false, false, manager.ErrTunnelChanging},
		{"unknown allowed", manager.TunnelUnknown, true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, err := tunnelActionDecision(tc.state, tc.start)
			if run != tc.run || !errors.Is(err, tc.err) {
				t.Fatalf("decision = (%v, %v), want (%v, %v)", run, err, tc.run, tc.err)
			}
		})
	}
}

func TestResolveTunnelChangeChecksProfileOnlyForStart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state manager.TunnelState
		start bool
		run   bool
		loads bool
	}{
		{"start stopped", manager.TunnelStopped, true, true, true},
		{"stop started", manager.TunnelStarted, false, true, false},
		{"noop start", manager.TunnelStarted, true, false, false},
		{"noop stop", manager.TunnelStopped, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaded := false
			tunnel := manager.Tunnel{Name: "office"}
			change, run, err := resolveTunnelChange(tunnel, "key", tc.state, tc.start, func() *dashboard.Profile {
				loaded = true
				return &dashboard.Profile{VPNOnly: true, Apps: []string{`C:\Apps\a.exe`}}
			})
			if err != nil || run != tc.run || loaded != tc.loads {
				t.Fatalf("run=%v loaded=%v err=%v, want run=%v loaded=%v", run, loaded, err, tc.run, tc.loads)
			}
			if run && (change.key != "key" || change.start != tc.start || change.tunnel.Name != "office") {
				t.Fatalf("change = %+v", change)
			}
		})
	}
}

func TestLaunchTunnelChangeReportsBusyAndResolverErrors(t *testing.T) {
	host := &dashboardHost{sessionState: sessionState{storageErr: errors.New("no storage")}}
	host.busy = opExits
	host.problems = nil
	if host.launchTunnelChange(staticTunnelChange(tunnelChange{tunnel: manager.Tunnel{Name: "x"}, start: true}), true, nil) {
		t.Fatal("launched while another operation was busy")
	}
	if len(host.problems) != 1 || host.problems[0] != busyProblem() {
		t.Fatalf("problems = %+v, want busy problem", host.problems)
	}
	host.busy = ""

	done := make(chan error, 1)
	resolver := func(context.Context) (tunnelChange, bool, error) {
		return tunnelChange{}, false, &tunnelProblemError{problem: dashboard.Problem{Kind: dashboard.KindDriverMissing, Message: "conflict"}}
	}
	if !host.launchTunnelChange(resolver, true, func(err error) { done <- err }) {
		t.Fatal("did not reserve the tunnel operation")
	}
	err := <-done
	if err == nil {
		t.Fatal("resolver conflict was not returned")
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.busy != "" || len(host.problems) != 1 || host.problems[0].Kind != dashboard.KindDriverMissing ||
		host.problems[0].Message != "conflict" {
		t.Fatalf("busy=%q problems=%+v", host.busy, host.problems)
	}
}

func TestPrimaryChangeBlockedDuringTunnelResolution(t *testing.T) {
	host := &dashboardHost{sessionState: sessionState{storageErr: errors.New("test")}}
	host.settings.MainTunnelName = "office"
	release := make(chan struct{})
	done := make(chan error, 1)
	host.mu.Lock()
	started := host.launchTunnelChangeLocked(func(context.Context) (tunnelChange, bool, error) {
		<-release
		return tunnelChange{}, false, nil
	}, true, func(err error) { done <- err })
	reserved := host.busy == opTunnel
	host.mu.Unlock()
	if !started || !reserved {
		close(release)
		t.Fatal("primary action did not reserve the operation before unlocking")
	}
	w := httptest.NewRecorder()
	host.handlePrimary(w, httptest.NewRequest(http.MethodPost, "/api/primary", strings.NewReader(`{"source":"local","name":""}`)))
	close(release)
	if err := <-done; err != nil || w.Code != http.StatusConflict || host.settings.MainTunnelName != "office" {
		t.Fatalf("status=%d primary=%s err=%v", w.Code, host.settings.MainTunnelName, err)
	}
}

func TestHTTPHelpers(t *testing.T) {
	recorder := httptest.NewRecorder()
	if requireMethod(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.MethodPost) {
		t.Fatal("GET accepted as POST")
	}
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
	host := &dashboardHost{}
	recorder = httptest.NewRecorder()
	if host.requireAdmin(recorder) || recorder.Code != http.StatusForbidden {
		t.Fatalf("non-admin accepted or wrong status %d", recorder.Code)
	}
	host.isAdmin = true
	recorder = httptest.NewRecorder()
	if !host.requireAdmin(recorder) {
		t.Fatal("admin rejected")
	}
}

func TestFileExtensionAndOperationNames(t *testing.T) {
	if got := withFileExtension(`C:\a\file`, ".zip"); got != `C:\a\file.zip` {
		t.Fatalf("extension = %q", got)
	}
	if got := withFileExtension(`C:\a\file.ZIP`, ".zip"); got != `C:\a\file.ZIP` {
		t.Fatalf("existing extension changed to %q", got)
	}
	for got, want := range map[string]string{
		opSignIn: "signin", opSignOut: "signout", opSetup: "setup", opTunnel: "tunnel",
		opExits: "exits", opSubnets: "subnets", opRoutes: "routes", opApps: "apps",
		opDeviceExits: "device-exits", opDelete: "delete", opImport: "import",
		opImportLink: "import-link", opEdit: "edit", opDriver: "driver",
	} {
		if got != want {
			t.Errorf("operation constant %q, want %q", got, want)
		}
	}
}
