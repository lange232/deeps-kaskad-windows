// Package icon exposes the application icon used by the window and the
// notification-area icons used by the tray.
package icon

import _ "embed"

//go:embed deeps-kaskad.ico
var product []byte

//go:embed tray-connected.ico
var trayConnected []byte

//go:embed tray-connecting.ico
var trayConnecting []byte

//go:embed tray-offline.ico
var trayOffline []byte

//go:embed tray-error.ico
var trayError []byte

// Product returns the ICO file contents. Wails accepts PNG or ICO data for both
// the window icon and the system tray icon.
func Product() []byte {
	return product
}

// The Tray* icons reflect the tunnel state: connected for a running tunnel,
// connecting for a tunnel that is changing state, offline for a stopped or
// unknown tunnel, and error for a tunnel that failed. The tooltip always
// names the state in words, so color is never the only indicator.
func TrayConnected() []byte  { return trayConnected }
func TrayConnecting() []byte { return trayConnecting }
func TrayOffline() []byte    { return trayOffline }
func TrayError() []byte      { return trayError }
