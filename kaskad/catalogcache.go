package kaskad

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type cachedCatalog struct {
	ETag    string        `json:"etag"`
	Catalog PresetCatalog `json:"catalog"`
}

func catalogCachePath(server string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	origin := sha256.Sum256([]byte(strings.ToLower(server)))
	return filepath.Join(dir, "DEEPS KASKAD", "presets", fmt.Sprintf("catalog-%x.json", origin[:])), nil
}

// LoadCachedCatalog returns the last fetched catalogue and its ETag. The
// catalogue can be large, so it lives in a cache file rather than the
// registry settings.
func LoadCachedCatalog(server string) (PresetCatalog, string, error) {
	path, err := catalogCachePath(server)
	if err != nil {
		return PresetCatalog{}, "", err
	}
	return loadCatalogCache(path)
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
	if len(cached.Catalog.Presets) == 0 && cached.Catalog.Version == "" {
		return PresetCatalog{}, "", errors.New("empty catalogue cache")
	}
	return cached.Catalog, cached.ETag, nil
}

// SaveCachedCatalog stores the catalogue and its ETag atomically.
func SaveCachedCatalog(server string, catalog PresetCatalog, etag string) error {
	path, err := catalogCachePath(server)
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
