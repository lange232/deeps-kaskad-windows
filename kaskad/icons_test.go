package kaskad

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == PresetIconRendererArg {
		if os.Getenv("KASKAD_TEST_SLOW_ICON") == "1" {
			time.Sleep(15 * time.Second)
		}
		if err := RenderPresetIcon(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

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
	var removed atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/static/icon.png":
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 12, 12)))
		case "/static/removed.png":
			if removed.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 12, 12)))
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
	if err != nil || validatePresetPNG(data) != nil {
		t.Fatalf("the cached file is not a valid PNG: %v", err)
	}
	if _, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/icon.png"}, dir); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("the cached icon was downloaded again: %d requests", hits.Load())
	}
	if err := os.WriteFile(path, []byte("stale partial file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if repaired, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/icon.png"}, dir); err != nil || repaired != path || hits.Load() != 2 {
		t.Fatalf("invalid cached icon was not repaired: %q, %v, %d requests", repaired, err, hits.Load())
	}
	expired := time.Now().Add(-presetIconCacheAge - time.Hour)
	if err := os.Chtimes(path, expired, expired); err != nil {
		t.Fatal(err)
	}
	if refreshed, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/icon.png"}, dir); err != nil || refreshed != path || hits.Load() != 3 {
		t.Fatalf("expired cached icon was not refreshed: %q, %v, %d requests", refreshed, err, hits.Load())
	}
	if err := os.Chtimes(path, expired, expired); err != nil {
		t.Fatal(err)
	}
	offline, cancel := context.WithCancel(context.Background())
	cancel()
	if cached, err := client.presetIconPath(offline, RoutePreset{IconPNG: "/static/icon.png"}, dir); err != nil || cached != path || hits.Load() != 3 {
		t.Fatalf("expired icon was not available offline: %q, %v, %d requests", cached, err, hits.Load())
	}

	removedPath, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/removed.png"}, dir)
	if err != nil || removedPath == "" {
		t.Fatalf("removed icon download: %q, %v", removedPath, err)
	}
	if err := os.Chtimes(removedPath, expired, expired); err != nil {
		t.Fatal(err)
	}
	removed.Store(true)
	if gone, err := client.presetIconPath(ctx, RoutePreset{IconPNG: "/static/removed.png"}, dir); err != nil || gone != "" {
		t.Fatalf("removed icon was served from the cache: %q, %v", gone, err)
	}
	if _, err := os.Stat(removedPath); !os.IsNotExist(err) {
		t.Fatalf("removed icon left a stale cache file: %v", err)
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

func TestPresetIconFallsBackToSVG(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the icon request included a session token")
		}
		hits.Add(1)
		if r.URL.Path != "/preset-icons/example.svg" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 20 50 25"><rect x="10" y="20" width="50" height="25" fill="#eda030"/></svg>`)
	}))
	defer server.Close()
	client := testClient(t, server, "session")
	dir := t.TempDir()
	preset := RoutePreset{Icon: "/preset-icons/example.svg", IconPNG: "/preset-icons/missing.png"}
	path, err := client.presetIconPath(context.Background(), preset, dir)
	if err != nil || path == "" {
		t.Fatalf("failed to rasterize the SVG fallback: %q, %v", path, err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	icon, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(icon.At(48, 48)); got != (color.NRGBA{R: 0xed, G: 0xa0, B: 0x30, A: 0xff}) {
		t.Fatalf("the SVG artwork was not rendered: %v", got)
	}
	if _, _, _, alpha := icon.At(48, 10).RGBA(); alpha != 0 {
		t.Fatal("the rectangular SVG was stretched into a square")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if cached, err := client.presetIconPath(ctx, preset, dir); err != nil || cached != path || hits.Load() != 2 {
		t.Fatalf("SVG icon was not available offline: %q, %v, %d requests", cached, err, hits.Load())
	}
}

func TestPresetSVGRejectsRecursiveReferences(t *testing.T) {
	data := []byte(`<svg viewBox="0 0 24 24"><defs><g id="a"><use href="#a"/></g></defs><use href="#a"/></svg>`)
	if _, err := rasterPresetSVG(data); err == nil {
		t.Fatal("self-referencing definitions must be rejected before rasterizing")
	}
}

func TestPresetIconRendererTimeout(t *testing.T) {
	t.Setenv("KASKAD_TEST_SLOW_ICON", "1")
	if _, err := renderPresetSVG(context.Background(), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow icon renderer was not stopped by its deadline: %v", err)
	}
}
