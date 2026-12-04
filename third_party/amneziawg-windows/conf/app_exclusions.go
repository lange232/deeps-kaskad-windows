package conf

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

const appExclusionsPrefix = "# amneziawg-ui-excluded-apps-v1: "
const MaxExcludedApps = 32
const maxAppMetadataBytes = 64 * 1024

func (cfg *Config) AppSelection() (apps []string, vpnOnly bool) {
	if cfg.VPNOnlyApps || len(cfg.IncludedApps) != 0 {
		return cfg.IncludedApps, true
	}
	return cfg.ExcludedApps, false
}

// VPNOnlyRouting reports the effective mode, not the retained UI selection.
func (cfg *Config) VPNOnlyRouting() bool {
	_, vpnOnly := cfg.AppSelection()
	return !cfg.AppRoutingDisabled && vpnOnly
}

// ActiveApps lists the selected applications whose individual switch is on.
// The metadata keeps disabled applications so they can be enabled again.
func (cfg *Config) ActiveApps() []string {
	apps, _ := cfg.AppSelection()
	if len(cfg.DisabledApps) == 0 {
		return apps
	}
	disabled := make(map[string]bool, len(cfg.DisabledApps))
	for _, path := range cfg.DisabledApps {
		disabled[appPathKey(path)] = true
	}
	active := make([]string, 0, len(apps))
	for _, path := range apps {
		if !disabled[appPathKey(path)] {
			active = append(active, path)
		}
	}
	return active
}

func (cfg *Config) SetAppEnabled(path string, enabled bool) {
	key := appPathKey(path)
	if enabled {
		out := cfg.DisabledApps[:0]
		for _, item := range cfg.DisabledApps {
			if appPathKey(item) != key {
				out = append(out, item)
			}
		}
		cfg.DisabledApps = out
		return
	}
	for _, item := range cfg.DisabledApps {
		if appPathKey(item) == key {
			return
		}
	}
	cfg.DisabledApps = append(cfg.DisabledApps, path)
}

// PruneDisabledApps drops switch states for applications that are no longer
// in the selection.
func (cfg *Config) PruneDisabledApps() {
	present := make(map[string]bool, len(cfg.DisabledApps))
	selected, _ := cfg.AppSelection()
	for _, path := range selected {
		present[appPathKey(path)] = true
	}
	out := cfg.DisabledApps[:0]
	for _, path := range cfg.DisabledApps {
		if present[appPathKey(path)] {
			out = append(out, path)
		}
	}
	cfg.DisabledApps = out
}

func (cfg *Config) AppEnabled(path string) bool {
	for _, item := range cfg.DisabledApps {
		if appPathKey(item) == appPathKey(path) {
			return false
		}
	}
	return true
}

func appPathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func (cfg *Config) SetAppSelection(apps []string, vpnOnly bool) {
	cfg.ExcludedApps, cfg.IncludedApps = nil, nil
	cfg.VPNOnlyApps = vpnOnly
	if vpnOnly {
		cfg.IncludedApps = apps
	} else {
		cfg.ExcludedApps = apps
	}
}

func (cfg *Config) ValidateAppSelection() error {
	if (cfg.VPNOnlyApps || len(cfg.IncludedApps) != 0) && len(cfg.ExcludedApps) != 0 {
		return errors.New("only one application routing mode may be configured")
	}
	apps, vpnOnly := cfg.AppSelection()
	if !vpnOnly && len(apps) == 0 && len(cfg.DisabledApps) == 0 {
		return nil
	}
	mode := "application exclusions"
	if vpnOnly {
		mode = "VPN-only apps"
		if runtime.GOARCH != "amd64" {
			return errors.New("VPN-only apps require the signed x64 routing driver")
		}
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("application exclusions require a 64-bit client")
	}
	if len(apps) > MaxExcludedApps {
		return fmt.Errorf("at most %d apps may be selected", MaxExcludedApps)
	}
	for _, path := range append(append([]string(nil), apps...), cfg.DisabledApps...) {
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".exe") ||
			strings.ContainsAny(path, "\x00\r\n") {
			return fmt.Errorf("expected a local executable path: %q", path)
		}
	}
	if cfg.AppRoutingDisabled || (!vpnOnly && len(apps) == 0) {
		return nil
	}
	if len(cfg.Peers) != 1 || cfg.Interface.TableOff {
		return fmt.Errorf("%s require a single-peer tunnel with automatic routes", mode)
	}
	var v4, v6 int
	for _, addr := range cfg.Interface.Addresses {
		if addr.IP.To4() != nil {
			v4++
		} else {
			v6++
		}
	}
	if v4 != 1 || v6 > 1 {
		return fmt.Errorf("%s require one tunnel IPv4 address and at most one IPv6 address", mode)
	}
	var default4, default6 bool
	for _, prefix := range cfg.Peers[0].AllowedIPs {
		if prefix.Cidr == 0 && prefix.IP.IsUnspecified() {
			if prefix.IP.To4() != nil {
				default4 = true
			} else {
				default6 = true
			}
		}
	}
	if vpnOnly {
		if !default4 || (v6 != 0 && !default6) {
			return errors.New("VPN-only apps require 0.0.0.0/0 in AllowedIPs and ::/0 if the tunnel has an IPv6 address")
		}
	} else if !default4 {
		return errors.New("application exclusions require 0.0.0.0/0 in AllowedIPs and the kill switch enabled")
	}
	return nil
}

type includedAppMetadata struct {
	IncludedApps []string `json:"vpnApps,omitempty"`
	EmptyVPNOnly bool     `json:"vpnOnly,omitempty"`
	ExcludedApps []string `json:"excludedApps,omitempty"`
	Disabled     bool     `json:"disabled,omitempty"`
	OffApps      []string `json:"offApps,omitempty"`
}

func packAppSelection(payload string, apps, offApps []string, vpnOnly, disabled bool) ([]byte, error) {
	if len(apps) == 0 && !disabled && !vpnOnly {
		return []byte(payload), nil
	}
	var value any = apps
	if vpnOnly || disabled || len(offApps) != 0 {
		// Older exclusion-aware clients reject the profile instead of
		// treating it as an ordinary full tunnel.
		policy := includedAppMetadata{Disabled: disabled, OffApps: offApps}
		if vpnOnly {
			policy.IncludedApps = apps
			policy.EmptyVPNOnly = len(apps) == 0
		} else {
			policy.ExcludedApps = apps
		}
		value = policy
	}
	metadata, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(metadata) > maxAppMetadataBytes {
		return nil, errors.New("application list is too large")
	}
	return []byte(appExclusionsPrefix + string(metadata) + "\n" + payload), nil
}

func unpackAppSelection(payload string) (string, []string, []string, bool, bool, error) {
	if !strings.HasPrefix(payload, appExclusionsPrefix) {
		return payload, nil, nil, false, false, nil
	}
	header, config, found := strings.Cut(payload, "\n")
	metadata := strings.TrimPrefix(header, appExclusionsPrefix)
	if !found || len(metadata) > maxAppMetadataBytes {
		return "", nil, nil, false, false, errors.New("invalid application routing metadata")
	}
	if strings.HasPrefix(metadata, "{") {
		var policy includedAppMetadata
		if err := json.Unmarshal([]byte(metadata), &policy); err != nil {
			return "", nil, nil, false, false, fmt.Errorf("decode application routing: %w", err)
		}
		if (policy.EmptyVPNOnly || len(policy.IncludedApps) != 0) && len(policy.ExcludedApps) != 0 {
			return "", nil, nil, false, false, errors.New("invalid application list in profile metadata")
		}
		if policy.EmptyVPNOnly || len(policy.IncludedApps) != 0 {
			return config, policy.IncludedApps, policy.OffApps, true, policy.Disabled, nil
		}
		if len(policy.ExcludedApps) == 0 {
			if !policy.Disabled {
				return "", nil, nil, false, false, errors.New("invalid application routing metadata")
			}
			return config, nil, policy.OffApps, false, true, nil
		}
		if !policy.Disabled && len(policy.OffApps) == 0 {
			return "", nil, nil, false, false, errors.New("invalid application routing metadata")
		}
		return config, policy.ExcludedApps, policy.OffApps, false, policy.Disabled, nil
	}
	var apps []string
	if err := json.Unmarshal([]byte(metadata), &apps); err != nil {
		return "", nil, nil, false, false, fmt.Errorf("decode application exclusions: %w", err)
	}
	return config, apps, nil, false, false, nil
}
