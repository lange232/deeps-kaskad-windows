package kaskad

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type cachedCatalog struct {
	ETag    string        `json:"etag"`
	Catalog PresetCatalog `json:"catalog"`
}

func catalogCachePath(scope string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	origin := sha256.Sum256([]byte(scope))
	return filepath.Join(dir, "DEEPS KASKAD", "presets", fmt.Sprintf("catalog-%x.json", origin[:])), nil
}

// LoadCachedCatalog returns the last catalogue and ETag for a panel account.
// Legacy caches were shared by accounts on one panel, so only the IDs from
// the current account's saved selection may be restored from one.
func LoadCachedCatalog(server, account string, legacySelected []string) (PresetCatalog, string, error) {
	origin := strings.ToLower(server)
	path, err := catalogCachePath(origin + "\x00" + account)
	if err != nil {
		return PresetCatalog{}, "", err
	}
	catalog, etag, err := loadCatalogCache(path)
	if !errors.Is(err, os.ErrNotExist) || len(legacySelected) == 0 {
		return catalog, etag, err
	}

	path, err = catalogCachePath(origin)
	if err != nil {
		return PresetCatalog{}, "", err
	}
	legacy, _, err := loadCatalogCache(path)
	if err != nil {
		return PresetCatalog{}, "", err
	}
	catalog = PresetCatalog{Version: legacy.Version, Stale: true}
	for _, preset := range legacy.Presets {
		if slices.Contains(legacySelected, preset.ID) {
			catalog.Presets = append(catalog.Presets, preset)
		}
	}
	// The filtered catalogue is incomplete. An online request must get
	// the full account-specific response instead of revalidating the old ETag.
	return catalog, "", nil
}

func loadCatalogCache(path string) (PresetCatalog, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PresetCatalog{}, "", err
	}
	var cached cachedCatalog
	if err := json.Unmarshal(data, &cached); err != nil {
		return PresetCatalog{}, "", err
	}
	if cached.Catalog.Presets == nil && cached.Catalog.Version == "" {
		return PresetCatalog{}, "", errors.New("empty catalogue cache")
	}
	return cached.Catalog, cached.ETag, nil
}

// SaveCachedCatalog stores the catalogue and its ETag atomically.
func SaveCachedCatalog(server, account string, catalog PresetCatalog, etag string) error {
	path, err := catalogCachePath(strings.ToLower(server) + "\x00" + account)
	if err != nil {
		return err
	}
	return saveCatalogCache(path, catalog, etag)
}

func saveCatalogCache(path string, catalog PresetCatalog, etag string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(cachedCatalog{ETag: etag, Catalog: catalog})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "catalog-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Close()
	} else {
		tmp.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
