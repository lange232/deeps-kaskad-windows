package kaskad

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResolveIconURL(t *testing.T) {
	client := &Client{base: "https://panel.example.org:8443"}
	got, err := client.resolveIconURL("/static/presets/telegram-1a2b3c.png")
	if err != nil || got != "https://panel.example.org:8443/static/presets/telegram-1a2b3c.png" {
		t.Fatalf("relative icon: %q, %v", got, err)
	}
	got, err = client.resolveIconURL("https://panel.example.org:8443/static/presets/telegram-1a2b3c.png")
	if err != nil || got != "https://panel.example.org:8443/static/presets/telegram-1a2b3c.png" {
		t.Fatalf("absolute icon: %q, %v", got, err)
	}
	for _, bad := range []string{
		"https://evil.example.org/icon.png",
		"http://panel.example.org:8443/icon.png",
		"//evil.example.org/icon.png",
		"/static/../secret.png?x=1",
		"/static/icon.png#fragment",
		"javascript:alert(1)",
	} {
		if _, err := client.resolveIconURL(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestPresetIconPath(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/static/icon.png":
			w.Header().Set("Content-Type", "image/png")
			fmt.Fprint(w, "png-bytes")
		case "/static/large.png":
			w.Header().Set("Content-Type", "image/png")
			fmt.Fprint(w, strings.Repeat("x", maxPresetIconSize+1))
		case "/static/page.html":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, ctx := testClient(t, server, "session"), context.Background()
	dir := t.TempDir()

	path, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/icon.png"}, dir)
	if err != nil || path == "" {
		t.Fatalf("download: %q, %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "png-bytes" {
		t.Fatalf("cached file: %q, %v", data, err)
	}
	if _, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/icon.png"}, dir); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("the cached icon was downloaded again: %d requests", hits.Load())
	}
	for _, icon := range []string{"/static/missing.png", "/static/page.html", ""} {
		if path, err := client.presetIconPath(ctx, RoutePreset{IconPNG: icon}, dir); err != nil || path != "" {
			t.Errorf("%q: %q, %v", icon, path, err)
		}
	}
	if _, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/large.png"}, dir); err == nil {
		t.Fatal("expected the size limit error")
	}
	if _, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "https://evil.example.org/icon.png"}, dir); err == nil {
		t.Fatal("expected the foreign origin error")
	}
}
