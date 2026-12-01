package dashboard

import (
	"fmt"
	"slices"
)

// Message is an informational or warning note for the Advanced section.
type Message struct {
	// Kind is "info" or "warning".
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

const (
	MessageInfo    = "info"
	MessageWarning = "warning"
)

// Advanced is the state of the Advanced page. Tunnel details are loaded for
// the selected profile only; the log is served separately because it changes
// every second.
type Advanced struct {
	Selected string           `json:"selected,omitempty"`
	Tunnels  []AdvancedTunnel `json:"tunnels"`
	Details  *TunnelDetails   `json:"details,omitempty"`
	Driver   DriverStatus     `json:"driver"`
	Notice   *Message         `json:"notice,omitempty"`
}

// AdvancedTunnel is one row of the Advanced tunnel list.
type AdvancedTunnel struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Own marks this PC's panel profile, which is edited on the dashboard.
	Own bool `json:"own,omitempty"`
	// Primary marks the tunnel the dashboard connects.
	Primary    bool `json:"primary,omitempty"`
	CanConnect bool `json:"canConnect"`
	CanDelete  bool `json:"canDelete"`
}

// TunnelDetails is the read-only detail card for one local profile.
type TunnelDetails struct {
	Name           string   `json:"name"`
	State          string   `json:"state"`
	Endpoint       string   `json:"endpoint,omitempty"`
	Addresses      []string `json:"addresses,omitempty"`
	DNS            []string `json:"dns,omitempty"`
	AllowedIPs     []string `json:"allowedIps,omitempty"`
	Handshake      string   `json:"handshake,omitempty"`
	TxBytes        uint64   `json:"txBytes"`
	RxBytes        uint64   `json:"rxBytes"`
	Traffic        string   `json:"traffic,omitempty"`
	Own            bool     `json:"own,omitempty"`
	Primary        bool     `json:"primary,omitempty"`
	CanConnect     bool     `json:"canConnect"`
	CanDelete      bool     `json:"canDelete"`
	CanEdit        bool     `json:"canEdit"`
	CanMakePrimary bool     `json:"canMakePrimary"`
}

// DriverStatus mirrors what the native test-driver page shows.
type DriverStatus struct {
	// Certificate is installed, partial, missing or unknown.
	Certificate string `json:"certificate"`
	// TestMode is active, off, willEnable, willDisable or unknown.
	TestMode        string `json:"testMode"`
	SecureBoot      bool   `json:"secureBoot"`
	DriverInstalled bool   `json:"driverInstalled"`
	Ready           bool   `json:"ready"`
	CanSetup        bool   `json:"canSetup"`
	CanRollback     bool   `json:"canRollback"`
	// Notice is a localized warning for the page.
	Notice string `json:"notice,omitempty"`
}

// LogLine is one ring-logger entry.
type LogLine struct {
	Time string `json:"time"`
	Text string `json:"text"`
}

// FormatBytes formats a byte count the way the native details card does.
func FormatBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n) / 1024
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		if value < 1024 || unit == "EiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return ""
}

// TailLog keeps the newest lines for the log view. The host caps the polled
// batch so a long-running client does not resend the whole ring buffer.
func TailLog(lines []LogLine, limit int) []LogLine {
	if limit <= 0 || len(lines) <= limit {
		return slices.Clone(lines)
	}
	return slices.Clone(lines[len(lines)-limit:])
}
