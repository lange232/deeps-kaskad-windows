package kaskad

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestSubnetDraftRefreshPreservesSwitches(t *testing.T) {
	var d SubnetDraft
	d.Refresh([]Subnet{{ID: 1, Enabled: true}, {ID: 2}, {ID: 3}})
	d.Toggle(d.Rows[0])
	d.Toggle(d.Rows[1])
	d.Refresh([]Subnet{{ID: 3, Enabled: true}, {ID: 1, Enabled: true}, {ID: 4, Enabled: true}})
	if !d.Dirty() || !slices.Equal(d.IDs(), []int{3, 4}) {
		t.Fatalf("refresh lost the manual switch or ignored panel changes: %v", d.IDs())
	}
	d.Toggle(d.Rows[1])
	if d.Dirty() || !slices.Equal(d.IDs(), []int{3, 1, 4}) {
		t.Fatalf("restoring the panel's selection left unsaved changes: %v", d.IDs())
	}
}

func TestSubnetDraftCanApplyEmptySelection(t *testing.T) {
	calls := make(chan struct{}, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- struct{}{}
		if err := r.ParseForm(); err != nil || r.Method != "POST" || r.URL.Path != "/api/me/subnets" ||
			r.Form.Get("config_id") != "7" || len(r.Form["subnet_id"]) != 0 {
			t.Errorf("unexpected request: %s %s %v (%v)", r.Method, r.URL, r.Form, err)
		}
	}))
	defer server.Close()
	client := testClient(t, server, "test")

	var d SubnetDraft
	d.Refresh([]Subnet{{ID: 1, Enabled: true}, {ID: 2, Enabled: true}})
	for _, row := range d.Rows {
		d.Toggle(row)
	}
	if !d.Dirty() || len(d.IDs()) != 0 || len(calls) != 0 {
		t.Fatalf("turning all switches off must only change the draft: %v", d.IDs())
	}
	if err := client.SetSubnets(context.Background(), 7, d.IDs()); err != nil {
		t.Fatal(err)
	}
	d.Commit()
	if d.Dirty() || len(d.IDs()) != 0 || len(calls) != 1 {
		t.Fatal("applying the selection should send one write and leave no unsaved changes")
	}
}
