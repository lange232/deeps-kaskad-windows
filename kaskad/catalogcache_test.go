package kaskad

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "presets", "catalog.json")
	catalog := PresetCatalog{Version: "v1", Presets: []RoutePreset{{ID: "telegram", Name: "Telegram", CIDRs: []string{"91.105.192.0/23"}}}}
	if err := saveCatalogCache(path, catalog, `"tag"`); err != nil {
		t.Fatal(err)
	}
	got, etag, err := loadCatalogCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if etag != `"tag"` || got.Version != "v1" || len(got.Presets) != 1 || got.Presets[0].ID != "telegram" {
		t.Fatalf("unexpected cache: %+v, %q", got, etag)
	}
}

func TestLegacyCatalogRestoresOnlySavedSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("HOME", dir)
	const server = "https://panel.example.org"
	const account = "user@example.test"
	selected := []string{"telegram", "u23-saved"}
	path, err := catalogCachePath(strings.ToLower(server))
	if err != nil {
		t.Fatal(err)
	}
	legacy := PresetCatalog{Version: "v1", Presets: []RoutePreset{
		{ID: "telegram"},
		{ID: "u23-saved"},
		{ID: "u23-not-selected"},
		{ID: "u45-other-account"},
	}}
	if err := saveCatalogCache(path, legacy, `"legacy"`); err != nil {
		t.Fatal(err)
	}
	got, etag, err := LoadCachedCatalog(server, account, selected)
	if err != nil || etag != "" || !got.Stale || len(got.Presets) != 2 ||
		got.Presets[0].ID != selected[0] || got.Presets[1].ID != selected[1] {
		t.Fatalf("unexpected filtered catalogue: %+v, %q, %v", got, etag, err)
	}
	if _, _, err := LoadCachedCatalog(server, "other@example.test", nil); err == nil {
		t.Fatal("a different account unexpectedly received the legacy catalogue")
	}

	// An empty current catalogue is authoritative, for example after the
	// panel removes its last preset. Never resurrect the legacy entries.
	if err := SaveCachedCatalog(server, account, PresetCatalog{Presets: []RoutePreset{}}, `"current"`); err != nil {
		t.Fatal(err)
	}
	got, etag, err = LoadCachedCatalog(server, account, selected)
	if err != nil || etag != `"current"` || len(got.Presets) != 0 {
		t.Fatalf("legacy catalogue overrode the current catalogue: %+v, %q, %v", got, etag, err)
	}
}
