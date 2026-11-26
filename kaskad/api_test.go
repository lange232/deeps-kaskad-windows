package kaskad

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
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
			fmt.Fprint(w, `{"config":{"id":42,"name":"windows-2","enabled":true}}`)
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
	if err != nil || cfg.ID != 42 || cfg.Name != "windows-2" {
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
			fmt.Fprint(w, `{"points":[{"rx":12,"tx":34}]}`)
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
	if traffic, err := c.Traffic(ctx, 42); err != nil || len(traffic.Points) != 1 || traffic.Points[0].RX != 12 || traffic.Points[0].TX != 34 {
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
