package kaskad

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, server *httptest.Server, token string) *Client {
	t.Helper()
	c, err := New(server.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = server.Client().Transport
	return c
}

func TestMeReadsPanelVersion(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "GET /api/me" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `{"email":"user@example.com","configs":[],"panel":{"version":"0.5.12","commit":"abc1234"}}`)
	}))
	defer server.Close()
	account, err := testClient(t, server, "session").Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if account.Panel.Version != "0.5.12" || account.Panel.Commit != "abc1234" {
		t.Fatalf("panel = %+v", account.Panel)
	}
}

func TestMeWithoutPanelBlock(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"email":"user@example.com","configs":[]}`)
	}))
	defer server.Close()
	account, err := testClient(t, server, "session").Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if account.Panel.Version != "" {
		t.Fatalf("panel version = %q, want empty", account.Panel.Version)
	}
}

func TestUpdateExitOrder(t *testing.T) {
	tests := []struct {
		name        string
		panel       string
		order       []int
		wantErr     error
		wantRequest bool
	}{
		{"save", `[{"id":7,"pinned":true},{"id":9},{"id":12}]`, []int{9, 12, 7}, nil, true},
		{"retry after success", `[{"id":9},{"id":12},{"id":7,"pinned":true}]`, []int{9, 12, 7}, nil, false},
		{"changed on panel", `[{"id":7},{"id":12},{"id":9}]`, []int{9, 12, 7}, ErrExitOrderChanged, false},
		{"unknown exit", `[]`, []int{9, 12, 18}, ErrInvalidExitOrder, false},
		{"duplicate exit", `[]`, []int{9, 9, 7}, ErrInvalidExitOrder, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var written atomic.Bool
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/me/exits":
					if r.URL.Query().Get("config_id") != "42" {
						t.Error("exits loaded for the wrong config")
					}
					fmt.Fprint(w, tt.panel)
				case "POST /api/me/exits/order":
					written.Store(true)
					if err := r.ParseForm(); err != nil || r.PostForm.Get("config_id") != "42" ||
						!reflect.DeepEqual(r.PostForm["exit_id"], []string{"9", "12", "7"}) {
						t.Errorf("unexpected config or exit priority: %v (%v)", r.PostForm, err)
					}
					fmt.Fprint(w, `{"ok":true}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			exits, err := testClient(t, server, "session").UpdateExitOrder(context.Background(), 42, []int{7, 9, 12}, tt.order)
			if !errors.Is(err, tt.wantErr) || written.Load() != tt.wantRequest {
				t.Fatalf("error = %v, order written = %v", err, written.Load())
			}
			if err == nil {
				draft := NewExitDraft(exits)
				if ids := draft.IDs(); !reflect.DeepEqual(ids, tt.order) || draft.Pin != 7 {
					t.Fatalf("returned order = %v, pinned exit = %d", ids, draft.Pin)
				}
			}
		})
	}
}

func TestProvisioning(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path != "/api/logout" {
			if err := r.ParseForm(); err != nil || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("invalid form: %v", err)
			}
		}
		if r.URL.Path != "/api/login" && r.Header.Get("Authorization") != "Bearer session" {
			t.Error("missing bearer token")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /api/login":
			if r.PostForm.Get("email") != "user@example.org" || r.PostForm.Get("password") != "test+&password" || r.Header.Get("Authorization") != "" {
				t.Error("incorrect login fields")
			}
			fmt.Fprintf(w, `{"email":"user@example.org","token":"session","expires_at":%d,"configs":[],"future_field":true}`, time.Now().Add(time.Hour).Unix())
		case "POST /api/me/configs":
			if r.PostForm.Get("device_id") != "1234567890abcdef" {
				t.Error("incorrect device field")
			}
			fmt.Fprint(w, `{"config":{"id":42,"name":"windows-2","enabled":true,"socks":true,"gateway":"10.80.0.1"}}`)
		case "GET /api/me/configs/42/conf":
			fmt.Fprint(w, "[Interface]\n")
		case "POST /api/logout":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	s, err := testClient(t, server, "").Login(ctx, "user@example.org", "test+&password")
	if err != nil || s.Token != "session" {
		t.Fatalf("login failed: %v", err)
	}
	c := testClient(t, server, s.Token)
	cfg, err := c.Create(ctx, "1234567890abcdef")
	if err != nil || cfg.ID != 42 || cfg.Name != "windows-2" || !cfg.Socks || cfg.Gateway != "10.80.0.1" {
		t.Fatalf("create: %+v, %v", cfg, err)
	}
	if text, err := c.Download(ctx, cfg.ID); err != nil || text != "[Interface]\n" {
		t.Fatalf("download failed: %v", err)
	}
	if err := c.Logout(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingAndStatistics(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		want := func(key string, values ...string) {
			if !reflect.DeepEqual(r.Form[key], values) {
				t.Errorf("%s: %s = %v, want %v", r.URL.Path, key, r.Form[key], values)
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/me/exits":
			want("config_id", "42")
			fmt.Fprint(w, `[{"id":8,"alive":null,"current":null,"status_fresh":false}]`)
		case "POST /api/me/exits/order":
			want("config_id", "42")
			want("exit_id", "8", "7")
			fmt.Fprint(w, `{"ok":true}`)
		case "POST /api/me/exits/pin":
			want("config_id", "42")
			if r.Form.Get("action") == "auto" {
				want("exit_id")
			} else {
				want("action", "pin")
				want("exit_id", "8")
			}
			fmt.Fprint(w, `{"ok":true}`)
		case "GET /api/me/subnets":
			want("config_id", "42")
			fmt.Fprint(w, `[{"id":9,"routes":"10.2.0.0/16","enabled":true}]`)
		case "POST /api/me/subnets":
			want("config_id", "42")
			if r.Form.Has("subnet_id") {
				want("subnet_id", "9", "10")
			}
			fmt.Fprint(w, `{"ok":true}`)
		case "GET /api/me/configs/42/traffic":
			want("hours", "24")
			fmt.Fprint(w, `{"step_seconds":300,"points":[{"ts":1700000000,"rx":12,"tx":34}]}`)
		case "POST /api/me/configs/42/toggle", "DELETE /api/me/configs/42":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c, ctx := testClient(t, server, "session"), context.Background()
	if exits, err := c.Exits(ctx, 42); err != nil || len(exits) != 1 || exits[0].Alive != nil || exits[0].Current != nil {
		t.Fatalf("exits: %+v, %v", exits, err)
	}
	if subnets, err := c.Subnets(ctx, 42); err != nil || len(subnets) != 1 || !subnets[0].Enabled {
		t.Fatalf("subnets: %+v, %v", subnets, err)
	}
	if traffic, err := c.Traffic(ctx, 42); err != nil || traffic.StepSeconds != 300 || len(traffic.Points) != 1 ||
		traffic.Points[0].TS != 1700000000 || traffic.Points[0].RX != 12 || traffic.Points[0].TX != 34 {
		t.Fatalf("traffic: %+v, %v", traffic, err)
	}
	for _, err := range []error{
		c.Order(ctx, 42, []int{8, 7}), c.Pin(ctx, 42, 8), c.Pin(ctx, 42, 0),
		c.SetSubnets(ctx, 42, []int{9, 10}), c.SetSubnets(ctx, 42, nil),
		c.Toggle(ctx, 42), c.Delete(ctx, 42),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoInsecureURLOrRedirect(t *testing.T) {
	for _, name := range []string{"http://panel.example.org", "https://user@panel.example.org", "https://panel.example.org/api", "https://panel.example.org/?token=abc"} {
		if _, err := New(name, "session"); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect was followed")
	}))
	defer destination.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := testClient(t, server, "session").Me(context.Background())
	var failure *HTTPError
	if !errors.As(err, &failure) || failure.Status != http.StatusTemporaryRedirect {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestErrorsDoNotExposeBody(t *testing.T) {
	for _, status := range []int{401, 422, 429} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, `{"detail":[{"input":"private data"}]}`)
			}))
			defer server.Close()
			_, err := testClient(t, server, "session").Me(context.Background())
			var failure *HTTPError
			if !errors.As(err, &failure) || failure.Status != status || err.Error() != fmt.Sprintf("Kaskad /api/me: HTTP %d", status) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCreateNamedDevice(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/me/configs" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Has("device_id") {
			t.Error("a new device must not send this PC's device_id")
		}
		if r.Form.Get("name") != "phone" {
			t.Errorf("unexpected name: %q", r.Form.Get("name"))
		}
		fmt.Fprint(w, `{"config":{"id":9,"name":"phone","enabled":true}}`)
	}))
	defer server.Close()
	cfg, err := testClient(t, server, "session").CreateNamed(context.Background(), "phone")
	if err != nil || cfg.ID != 9 {
		t.Fatalf("CreateNamed failed: %+v, %v", cfg, err)
	}
}

func TestPresets(t *testing.T) {
	const etag = `"catalog-1"`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/me/presets" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer session" {
			t.Error("missing bearer token")
		}
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		fmt.Fprint(w, `{"version":"2026-11-28T06:17:00+00:00","stale":true,"presets":[`+
			`{"id":"telegram","name":"Telegram","description":"Official ranges.","cidrs":["91.105.192.0/23","91.108.4.0/22"],`+
			`"source":"lord-alfred/ipranges","fetched":1795800000,"icon":"/static/presets/telegram-1a2b3c.svg"}]}`)
	}))
	defer server.Close()
	client, ctx := testClient(t, server, "session"), context.Background()
	catalog, tag, notModified, err := client.Presets(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if notModified || tag != etag || !catalog.Stale || len(catalog.Presets) != 1 {
		t.Fatalf("unexpected catalogue: %+v, tag=%q, notModified=%t", catalog, tag, notModified)
	}
	preset := catalog.Presets[0]
	if preset.ID != "telegram" || preset.Icon != "/static/presets/telegram-1a2b3c.svg" ||
		!reflect.DeepEqual(preset.CIDRs, []string{"91.105.192.0/23", "91.108.4.0/22"}) {
		t.Fatalf("unexpected preset: %+v", preset)
	}
	if _, tag2, notModified, err := client.Presets(ctx, tag); err != nil || !notModified || tag2 != tag {
		t.Fatalf("conditional request: tag=%q, notModified=%t, err=%v", tag2, notModified, err)
	}
}

func TestPresetsErrors(t *testing.T) {
	mode := ""
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "busy":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "broken":
			fmt.Fprint(w, `{"presets":`)
		default:
			fmt.Fprint(w, `{"version":"v","stale":false,"presets":[]}`)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	if catalog, _, notModified, err := testClient(t, server, "session").Presets(ctx, ""); err != nil || notModified || len(catalog.Presets) != 0 {
		t.Fatalf("empty catalogue: %+v, %t, %v", catalog, notModified, err)
	}
	mode = "busy"
	_, _, _, err := testClient(t, server, "session").Presets(ctx, "")
	var failure *HTTPError
	if !errors.As(err, &failure) || failure.Status != http.StatusServiceUnavailable {
		t.Fatalf("expected the HTTP error, got %v", err)
	}
	mode = "broken"
	if _, _, _, err := testClient(t, server, "session").Presets(ctx, ""); err == nil || err.Error() != "invalid Kaskad response" {
		t.Fatalf("expected the invalid response error, got %v", err)
	}
}
