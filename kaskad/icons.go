package kaskad

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"deepskaskad/windows/version"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

const (
	maxPresetIconSize       = 256 << 10
	maxPresetIconDimension  = 1024
	presetIconRenderTimeout = 2 * time.Second
	// The cache is keyed by the icon address, so artwork replaced at the same
	// address would otherwise stay stale forever.
	presetIconCacheAge = 7 * 24 * time.Hour
)

var errPresetIconGone = errors.New("the panel no longer serves this preset icon")

// PresetIconRendererArg is the private command used by the icon worker.
const PresetIconRendererArg = "/renderpreseticon"

// PresetIconPath returns a cached PNG, rasterizing SVG artwork when needed.
// The panel serves icons publicly; requests do not include the session token.
func (c *Client) PresetIconPath(ctx context.Context, preset RoutePreset) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return c.presetIconPath(ctx, preset, filepath.Join(dir, "DEEPS KASKAD", "presets"))
}

func (c *Client) presetIconPath(ctx context.Context, preset RoutePreset, dir string) (string, error) {
	type source struct{ address, path string }
	var sources []source
	var iconErr error
	stale := "" // the last valid artwork, kept when the panel cannot be reached
	for _, ref := range []string{strings.TrimSpace(preset.IconPNG), strings.TrimSpace(preset.Icon)} {
		if ref == "" {
			continue
		}
		address, err := c.resolveIconURL(ref)
		if err != nil {
			iconErr = errors.Join(iconErr, err)
			continue
		}
		if len(sources) > 0 && address == sources[0].address {
			continue
		}
		sum := sha256.Sum256([]byte(address))
		path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".png")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() <= maxPresetIconSize {
			if data, err := os.ReadFile(path); err == nil && validatePresetPNG(data) == nil {
				if time.Since(info.ModTime()) < presetIconCacheAge {
					return path, nil
				}
				if stale == "" {
					stale = path
				}
			}
		}
		sources = append(sources, source{address, path})
	}
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			iconErr = errors.Join(iconErr, err)
			break
		}
		path, err := c.downloadPresetIcon(ctx, src.address, src.path)
		if path != "" {
			return path, nil
		}
		if errors.Is(err, errPresetIconGone) {
			// The panel removed the artwork; do not resurrect the old copy.
			if stale == src.path {
				stale = ""
			}
			_ = os.Remove(src.path)
		}
		iconErr = errors.Join(iconErr, err)
	}
	if stale != "" {
		// An expired icon is better than none while the panel is unavailable.
		return stale, nil
	}
	if errors.Is(iconErr, errPresetIconGone) {
		return "", nil
	}
	return "", iconErr
}

func (c *Client) downloadPresetIcon(ctx context.Context, address, path string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", version.HTTPProduct)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach the Kaskad panel: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return "", errPresetIconGone
	default:
		return "", nil
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if kind != "image/png" && kind != "image/svg+xml" {
		return "", nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPresetIconSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPresetIconSize {
		return "", errors.New("the preset icon is too large")
	}
	if kind == "image/svg+xml" {
		data, err = renderPresetSVG(ctx, data)
	} else {
		err = validatePresetPNG(data)
	}
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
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

func validatePresetPNG(data []byte) error {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if max(config.Width, config.Height) > maxPresetIconDimension {
		return errors.New("the preset icon's dimensions are too large")
	}
	_, err = png.Decode(bytes.NewReader(data))
	return err
}

func renderPresetSVG(ctx context.Context, data []byte) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// Run the SVG renderer in a separate process so a deadline can stop the
	// rendering itself, including pathological paths in otherwise small files.
	ctx, cancel := context.WithTimeout(ctx, presetIconRenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, PresetIconRendererArg)
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = 250 * time.Millisecond
	pngData, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return pngData, err
}

// RenderPresetIcon reads a single bounded SVG and writes the PNG in the
// dedicated renderer process. It does not access the panel or the cache.
func RenderPresetIcon(input io.Reader, output io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(input, maxPresetIconSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxPresetIconSize {
		return errors.New("the preset icon is too large")
	}
	pngData, err := rasterPresetSVG(data)
	if err != nil {
		return err
	}
	_, err = output.Write(pngData)
	return err
}

func rasterPresetSVG(data []byte) (_ []byte, err error) {
	if err := validatePresetSVG(data); err != nil {
		return nil, err
	}
	// A malformed upload must not bring down the client if the renderer panics.
	defer func() {
		if recover() != nil {
			err = errors.New("invalid SVG preset icon")
		}
	}()
	icon, err := oksvg.ReadReplacingCurrentColor(bytes.NewReader(data), "#fab283")
	if err != nil {
		return nil, err
	}
	view := icon.ViewBox
	if !(view.W > 0 && view.H > 0) || math.IsInf(view.W, 0) || math.IsInf(view.H, 0) || len(icon.SVGPaths) == 0 {
		return nil, errors.New("the SVG preset icon has no drawable area")
	}
	const size = 96
	scale := size / max(view.W, view.H)
	if math.IsInf(scale, 0) {
		return nil, errors.New("invalid SVG preset icon dimensions")
	}
	left, top := (size-view.W*scale)/2, (size-view.H*scale)/2
	icon.Transform = rasterx.Identity.Translate(left, top).Scale(scale, scale).Translate(-view.X, -view.Y)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	scanner := rasterx.NewScannerGV(size, size, img, img.Bounds())
	icon.Draw(rasterx.NewDasher(size, size, scanner), 1)
	for offset := 3; offset < len(img.Pix); offset += 4 {
		if img.Pix[offset] != 0 {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, err
			}
			return buf.Bytes(), nil
		}
	}
	return nil, errors.New("the SVG preset icon has no visible artwork")
}

func validatePresetSVG(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var elements, references, definitions int
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			if elements == 0 {
				return errors.New("empty SVG preset icon")
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch element := token.(type) {
		case xml.StartElement:
			elements++
			if (elements == 1 && element.Name.Local != "svg") || elements > 4096 {
				return errors.New("invalid SVG preset icon")
			}
			switch element.Name.Local {
			case "defs":
				definitions++
			case "use":
				// Nested references inside definitions can recurse or expand
				// without bound in the SVG renderer.
				references++
				if definitions > 0 || references > 16 {
					return errors.New("the SVG preset icon has unsupported references")
				}
			}
		case xml.EndElement:
			if element.Name.Local == "defs" {
				definitions--
			}
		}
	}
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
