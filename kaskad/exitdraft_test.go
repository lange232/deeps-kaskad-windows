package kaskad

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestExitDraft(t *testing.T) {
	current := true
	d := NewExitDraft([]Exit{{ID: 1, Current: &current}, {ID: 2, Pinned: true}, {ID: 3}})
	if d.Dirty() || d.Pin != 2 {
		t.Fatalf("unexpected initial draft: %+v", d)
	}
	if to := d.Move(0, 3); to != 2 || !slices.Equal(d.IDs(), []int{2, 3, 1}) || d.Rows[to].Current != &current || !d.Dirty() {
		t.Fatal("moving a row did not preserve its identity and live status")
	}
	if to := d.Move(2, 0); to != 0 || d.Dirty() {
		t.Fatal("moving back should restore baseline")
	}
	d.TogglePin(1)
	if d.Pin != 0 || !d.Dirty() {
		t.Fatal("clicking the existing pin should select automatic mode")
	}
	d.TogglePin(1)
	if d.Pin != 2 || d.Dirty() {
		t.Fatal("restoring the initial pin should clear the draft")
	}
	if d.Move(0, -1) != -1 || d.Move(-1, 0) != -1 || d.Move(1, 2) != 1 || d.Dirty() {
		t.Fatal("invalid drops or neighboring gaps should not reorder")
	}
}

func TestExitDraftRefreshPreservesEdits(t *testing.T) {
	d := NewExitDraft([]Exit{{ID: 1}, {ID: 2, Pinned: true}, {ID: 3}})
	d.Move(2, 0)
	d.TogglePin(0)
	current := true
	d.Refresh([]Exit{{ID: 2, Pinned: true, Current: &current}, {ID: 3}, {ID: 4}})
	if !slices.Equal(d.IDs(), []int{3, 2, 4}) || d.Pin != 3 || !d.Dirty() || d.Rows[1].Current != &current {
		t.Fatalf("refresh lost the draft or the current exit: %+v", d)
	}
	d.Refresh([]Exit{{ID: 4}, {ID: 2, Pinned: true}})
	if d.Pin != 2 || d.PinChanged() || !slices.Equal(d.IDs(), []int{2, 4}) {
		t.Fatalf("refresh retained a revoked exit: %+v", d)
	}
	d.Refresh([]Exit{{ID: 2, Pinned: true}, {ID: 4}})
	if d.Dirty() {
		t.Fatal("a matching server state should clear the draft")
	}
}

func TestExitDraftSavePartialRetry(t *testing.T) {
	calls := make(chan string, 6)
	attempts := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Method + " " + r.URL.Path
		if err := r.ParseForm(); err != nil || r.Form.Get("config_id") != "7" {
			t.Errorf("unexpected form: %v, %v", r.Form, err)
		}
		switch r.URL.Path {
		case "/api/me/exits/order":
			if !slices.Equal(r.Form["exit_id"], []string{"2", "1"}) {
				t.Errorf("bad order: %v", r.Form["exit_id"])
			}
		case "/api/me/exits/pin":
			if r.Form.Get("action") != "auto" {
				t.Errorf("expected automatic policy: %v", r.Form)
			}
			attempts++
			if attempts == 1 {
				w.WriteHeader(http.StatusBadGateway)
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	d := NewExitDraft([]Exit{{ID: 1, Pinned: true}, {ID: 2}})
	d.Move(0, 2)
	d.TogglePin(1)
	c := testClient(t, server, "test")
	ctx := context.Background()
	if order, err := d.Save(ctx, c, 7); !order || err == nil || !d.Dirty() {
		t.Fatalf("expected partial save, order=%t err=%v dirty=%t", order, err, d.Dirty())
	}
	d.Refresh([]Exit{{ID: 2}, {ID: 1, Pinned: true}})
	if order, err := d.Save(ctx, c, 7); order || err != nil || d.Dirty() {
		t.Fatalf("retry must save only pin, order=%t err=%v dirty=%t", order, err, d.Dirty())
	}
	if order, err := d.Save(ctx, c, 7); order || err != nil {
		t.Fatalf("clean draft: order=%t err=%v", order, err)
	}
	got := make([]string, 0, len(calls))
	for len(calls) != 0 {
		got = append(got, <-calls)
	}
	if !slices.Equal(got, []string{"POST /api/me/exits/order", "POST /api/me/exits/pin", "POST /api/me/exits/pin"}) {
		t.Fatalf("unexpected writes: %v", got)
	}
}
