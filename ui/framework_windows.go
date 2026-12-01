package ui

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// WailsUIEnabled selects the experimental Wails interface. It is opt-in so the
// native interface stays available while the new one reaches parity.
func WailsUIEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\DEEPS KASKAD`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetStringValue("UI")
	return err == nil && strings.EqualFold(value, "wails")
}
