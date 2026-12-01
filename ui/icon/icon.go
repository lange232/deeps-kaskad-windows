// Package icon exposes the application icon, so both the native and the Wails
// interfaces use the single copy shipped in this directory.
package icon

import _ "embed"

//go:embed deeps-kaskad.ico
var product []byte

// Product returns the ICO file contents. Wails accepts PNG or ICO data for both
// the window icon and the system tray icon.
func Product() []byte {
	return product
}
