//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
)

func refreshTestHost(t *testing.T, server string) *dashboardHost {
	t.Helper()
	client, err := kaskad.New(server, "test")
	if err != nil {
		t.Fatal(err)
	}
	h := newDashboardHost(nil, nil, false, nil, nil)
	h.lifetime = t.Context()
	h.setPanelClientLocked(client)
	return h
}

func TestDashboardRevokedSession(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	h.settings.Token, h.settings.ExpiresAt = "test", 123
	h.settings.MainTunnelSource, h.settings.MainTunnelName = "local", "office"
	h.account.Email = "old@example.org"
	h.exits = kaskad.NewExitDraft([]kaskad.Exit{{ID: 1}})
	h.subnets.Refresh([]kaskad.Subnet{{ID: 2}})
	h.exitsLoaded, h.subnetsLoaded = true, true
	h.mu.Lock()
	defer h.mu.Unlock()
	scope := h.readContextLocked()
	if h.panelFailedLocked(&kaskad.HTTPError{Status: 503}) {
		t.Fatal("temporary failure changed credentials")
	}
	before := h.buildStateLocked(false)
	if !before.SignedIn || len(before.Exits.Rows) != 1 || len(before.Subnets.Rows) != 1 {
		t.Fatal("temporary failure discarded cached rows")
	}
	if !h.panelFailedLocked(&kaskad.HTTPError{Status: 401}) {
		t.Fatal("revocation did not request persistence")
	}
	after := h.buildStateLocked(false)
	if after.SignedIn || after.ExpiresAt != 0 || h.settings.Token != "" || h.account.Email != "" ||
		scope.Err() == nil || h.panelErr != nil || h.primaryName() != "office" {
		t.Fatal("revocation did not clear the session or changed the local selection")
	}
	if after.Exits.Section.Loaded || after.Subnets.Section.Loaded ||
		len(after.Exits.Rows) != 0 || len(after.Subnets.Rows) != 0 {
		t.Fatal("revoked session still exposes cached rows")
	}
}

func TestDashboardRefreshSessionReplacement(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	old := h.beginPanelRefresh()
	if old == nil || h.beginPanelRefresh() != nil {
		t.Fatal("only one refresh per selection is allowed")
	}
	next, err := kaskad.New("https://panel.example.org", "new")
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.resetSessionViewsLocked(next)
	h.mu.Unlock()
	current := h.beginPanelRefresh()
	if current == nil || old.ctx.Err() == nil {
		t.Fatal("new session waited for previous request")
	}
	if h.finishPanelRefresh(old, panelResult{}, &kaskad.HTTPError{Status: 401}) ||
		h.client != next || h.refresh != current || h.panelErr != nil {
		t.Fatal("late authorization failure changed the new session")
	}
	result := panelResult{account: kaskad.Account{Email: "new@example.org"}}
	if !h.finishPanelRefresh(current, result, nil) || h.account.Email != result.account.Email {
		t.Fatal("new session response was lost")
	}
}

func TestDashboardRefreshSelectionRoundTrip(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	h.settings.MainTunnelSource = "local"
	h.settings.MainTunnelName, h.settings.MainTunnelKey = "a", "key-a"
	h.local = &manager.Tunnel{Name: "a"}
	old := h.beginLocalRead()
	panel := h.beginPanelRefresh()
	session := h.sessionReads
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-old.ctx.Done()
		h.applyLocal(old, &localResult{local: &manager.Tunnel{Name: "stale"}})
		h.finishPanelRefresh(panel, panelResult{account: kaskad.Account{Email: "stale"}}, nil)
	}()
	h.mu.Lock()
	for _, name := range []string{"b", "a"} {
		previous := h.primarySelectionLocked()
		h.settings.MainTunnelName, h.settings.MainTunnelKey = name, "key-"+name
		h.switchPrimaryLocked(previous, h.primarySelectionLocked())
	}
	h.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("old profile was not cancelled")
	}
	if session.Err() != nil || h.local == nil || h.local.Name != "a" || h.account.Email != "" {
		t.Fatal("profile switch cancelled the account or accepted stale data")
	}
}

func TestDashboardLocalReadOrder(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	first, second := h.beginLocalRead(), h.beginLocalRead()
	second.started = first.started.Add(time.Millisecond)
	h.applyLocal(second, &localResult{keys: map[string]string{"a": "new"}})
	h.applyLocal(first, &localResult{keys: map[string]string{"a": "old"}})
	if h.tunnelKeys["a"] != "new" {
		t.Fatal("older refresh replaced the key cache")
	}
	job := h.beginLocalRead()
	job.started = second.started.Add(time.Millisecond)
	h.invalidateTunnelKeys()
	h.applyLocal(job, &localResult{keys: map[string]string{"a": "old"}})
	if len(h.tunnelKeys) != 0 {
		t.Fatal("invalidated key restored")
	}
}

func TestDashboardRejectsSupersededSelection(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	h.selectionRequest = 1
	h.invalidateTunnelKeys()
	if changed, err := h.selectPrimary(1, "local", "gone", ""); changed || err != nil || len(h.problems) != 0 {
		t.Fatal("late key lookup replaced the current selection or error")
	}
}

func TestDashboardRefreshPreservesNewerChanges(t *testing.T) {
	h := refreshTestHost(t, "https://panel.example.org")
	h.settings.OwnConfig = kaskad.Config{ID: 7}
	h.own = h.settings.OwnConfig
	job := h.beginPanelRefresh()
	h.exitOrderRevision++
	h.subnetRevision++
	h.exits = kaskad.NewExitDraft([]kaskad.Exit{{ID: 5}})
	h.subnets.Refresh([]kaskad.Subnet{{ID: 6}})
	result := panelResult{own: h.own, exits: []kaskad.Exit{{ID: 1}}, subnets: []kaskad.Subnet{{ID: 2}}}
	if !h.finishPanelRefresh(job, result, nil) || h.exits.Rows[0].ID != 5 || h.subnets.Rows[0].ID != 6 {
		t.Fatal("late refresh replaced a saved exit or subnet")
	}
	job = h.beginPanelRefresh()
	h.accountRevision++
	h.account.Email = "current@example.org"
	if h.finishPanelRefresh(job, result, nil) || h.account.Email != "current@example.org" || h.refresh != nil {
		t.Fatal("device update lost or refresh still marked busy")
	}
}

func TestDashboardCancelsInFlightPanelRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	original := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = original }()
	h := refreshTestHost(t, server.URL)
	job := h.beginPanelRefresh()
	done := make(chan error, 1)
	go func() {
		result, err := job.fetch(false)
		h.finishPanelRefresh(job, result, err)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	h.mu.Lock()
	h.setPanelClientLocked(nil)
	h.mu.Unlock()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || h.panelErr != nil {
			t.Fatalf("cancelled request: %v, panel: %v", err, h.panelErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request continued after logout")
	}
}
