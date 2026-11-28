package kaskad

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const maxPresetIconSize = 256 << 10

// PresetIconPath returns a local cached PNG icon for the preset, downloading
// it from the panel on first use. Icons are served publicly, so the session
// token is never sent. An empty path means the preset has no usable icon and
// the caller shows a generic one.
func (c *Client) PresetIconPath(ctx context.Context, preset RoutePreset) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return c.presetIconPath(ctx, preset, filepath.Join(dir, "DEEPS KASKAD", "presets"))
}

func (c *Client) presetIconPath(ctx context.Context, preset RoutePreset, dir string) (string, error) {
	icon := strings.TrimSpace(preset.IconPNG)
	if icon == "" {
		return "", nil
	}
	address, err := c.resolveIconURL(icon)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(address))
	path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".png")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach the Kaskad panel: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil
	}
	if kind := resp.Header.Get("Content-Type"); !strings.HasPrefix(kind, "image/png") {
		return "", nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPresetIconSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPresetIconSize {
		return "", errors.New("the preset icon is too large")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "icon-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Close()
	} else {
		tmp.Close()
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// resolveIconURL accepts only an absolute path from the panel root or an
// https URL on the panel's own host: the client must never fetch assets from
// a foreign origin.
func (c *Client) resolveIconURL(icon string) (string, error) {
	if strings.HasPrefix(icon, "/") && !strings.HasPrefix(icon, "//") {
		if strings.ContainsAny(icon, "?#") {
			return "", errors.New("invalid preset icon")
		}
		return c.base + icon, nil
	}
	parsed, err := url.Parse(icon)
	if err != nil {
		return "", errors.New("invalid preset icon")
	}
	host := strings.TrimPrefix(c.base, "https://")
	if parsed.Scheme != "https" || parsed.Host != host || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("the preset icon is not served by the panel")
	}
	return parsed.String(), nil
}
