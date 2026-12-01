//go:build windows

package windowstate

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// The Wails window geometry lives next to the opt-in UI flag and the account
// settings, but uses its own value names so the native interface's settings are
// never touched.
const registryKeyPath = `Software\DEEPS KASKAD`

const (
	valueX      = "WailsWindowX"
	valueY      = "WailsWindowY"
	valueWidth  = "WailsWindowWidth"
	valueHeight = "WailsWindowHeight"

	// maxDimension rejects nonsense values left over from a damaged profile.
	maxDimension = 20000
)

// Load returns the remembered window rectangle, or nil when nothing usable has
// been stored yet.
func Load() *Rect {
	key, err := registry.OpenKey(registry.CURRENT_USER, registryKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer key.Close()

	var rect Rect
	for _, field := range []struct {
		name string
		dst  *int
	}{
		{valueX, &rect.X},
		{valueY, &rect.Y},
		{valueWidth, &rect.Width},
		{valueHeight, &rect.Height},
	} {
		value, _, err := key.GetIntegerValue(field.name)
		if err != nil {
			return nil
		}
		// Coordinates and sizes are stored as signed 32-bit values; secondary
		// monitors may lie at negative coordinates.
		*field.dst = int(int32(uint32(value)))
	}

	if rect.Width <= 0 || rect.Height <= 0 || rect.Width > maxDimension || rect.Height > maxDimension {
		return nil
	}
	return &rect
}

// Save stores the current window rectangle for the next run.
func Save(rect Rect) error {
	if rect.Width <= 0 || rect.Height <= 0 || rect.Width > maxDimension || rect.Height > maxDimension {
		return errors.New("windowstate: refusing to store an unusable window rectangle")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, registryKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	var saveErr error
	for _, field := range []struct {
		name  string
		value int
	}{
		{valueX, rect.X},
		{valueY, rect.Y},
		{valueWidth, rect.Width},
		{valueHeight, rect.Height},
	} {
		if err := key.SetDWordValue(field.name, uint32(int32(field.value))); err != nil && saveErr == nil {
			saveErr = err
		}
	}
	return saveErr
}
