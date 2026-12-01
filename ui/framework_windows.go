package ui

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// WailsUIEnabled reports whether the Wails interface should be used. Wails is
// the default interface; HKCU\Software\DEEPS KASKAD\UI = walk (or native)
// selects the classic interface for one release. A missing value or any other
// value keeps Wails selected.
func WailsUIEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\DEEPS KASKAD`, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer key.Close()
	value, _, err := key.GetStringValue("UI")
	if err != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "walk", "native":
		return false
	default:
		return true
	}
}
