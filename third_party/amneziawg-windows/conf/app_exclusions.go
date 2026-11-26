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

func (cfg *Config) ValidateAppExclusions() error {
	if len(cfg.ExcludedApps) == 0 {
		return nil
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("application exclusions require a 64-bit client")
	}
	if len(cfg.ExcludedApps) > MaxExcludedApps {
		return fmt.Errorf("at most %d apps may be excluded", MaxExcludedApps)
	}
	for _, path := range cfg.ExcludedApps {
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".exe") ||
			strings.ContainsAny(path, "\x00\r\n") {
			return fmt.Errorf("expected a local executable path: %q", path)
		}
	}
	if len(cfg.Peers) != 1 || cfg.Interface.TableOff {
		return errors.New("application exclusions require a single-peer tunnel with automatic routes")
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
		return errors.New("application exclusions require one tunnel IPv4 address and at most one IPv6 address")
	}
	for _, prefix := range cfg.Peers[0].AllowedIPs {
		if ip := prefix.IP.To4(); ip != nil && prefix.Cidr == 0 && ip[0]|ip[1]|ip[2]|ip[3] == 0 {
			return nil
		}
	}
	return errors.New("application exclusions require 0.0.0.0/0 in AllowedIPs and the kill switch enabled")
}

func packAppExclusions(payload string, apps []string) ([]byte, error) {
	if len(apps) == 0 {
		return []byte(payload), nil
	}
	metadata, err := json.Marshal(apps)
	if err != nil {
		return nil, err
	}
	if len(metadata) > maxAppMetadataBytes {
		return nil, errors.New("application exclusion list is too large")
	}
	return []byte(appExclusionsPrefix + string(metadata) + "\n" + payload), nil
}

func unpackAppExclusions(payload string) (string, []string, error) {
	if !strings.HasPrefix(payload, appExclusionsPrefix) {
		return payload, nil, nil
	}
	header, config, found := strings.Cut(payload, "\n")
	metadata := strings.TrimPrefix(header, appExclusionsPrefix)
	if !found || len(metadata) > maxAppMetadataBytes {
		return "", nil, errors.New("invalid application exclusion metadata")
	}
	var apps []string
	if err := json.Unmarshal([]byte(metadata), &apps); err != nil {
		return "", nil, fmt.Errorf("decode application exclusions: %w", err)
	}
	return config, apps, nil
}
