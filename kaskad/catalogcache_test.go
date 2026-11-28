package kaskad

import (
	"path/filepath"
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
