package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

var (
	errRoutePoliciesDisabled = errors.New("route policies disabled")
	errRoutePoliciesUnknown  = errors.New("cannot determine active route policy setting")
)

// Query only the active stack. The persistent setting may differ until reboot.
func checkRoutePolicies(family int) error {
	return queryRoutePolicies(family, readActiveGlobals)
}

func queryRoutePolicies(family int, read func(...string) ([]byte, error)) error {
	var protocol string
	switch family {
	case windows.AF_INET:
		protocol = "ipv4"
	case windows.AF_INET6:
		protocol = "ipv6"
	default:
		return windows.ERROR_INVALID_PARAMETER
	}
	output, err := read("interface", protocol, "show", "global", "store=active")
	if err != nil {
		return fmt.Errorf("%w: netsh %s: %w", errRoutePoliciesUnknown, protocol, err)
	}
	return parseRoutePolicies(output)
}

func readActiveGlobals(args ...string) ([]byte, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "netsh.exe"), args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return output, err
}

// netsh localizes the field label and can use the console or system code
// page for redirected output. Never infer the setting from line position.
func parseRoutePolicies(output []byte) error {
	if bytes.HasPrefix(output, []byte{0xff, 0xfe}) {
		var err error
		output, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(output)
		if err != nil {
			return errRoutePoliciesUnknown
		}
	}
	found := false
	result := errRoutePoliciesUnknown
	for line := range strings.SplitSeq(strings.TrimPrefix(string(output), "\ufeff"), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !routePolicyLabel(strings.TrimSpace(key)) {
			continue
		}
		if found {
			return errRoutePoliciesUnknown
		}
		found = true
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "enabled":
			result = nil
		case "disabled":
			result = errRoutePoliciesDisabled
		default:
			return errRoutePoliciesUnknown
		}
	}
	return result
}

func routePolicyLabel(key string) bool {
	if utf8.ValidString(key) {
		return strings.EqualFold(key, "Route Policies") || strings.EqualFold(key, "Политики маршрутов")
	}
	for _, cp := range []*charmap.Charmap{charmap.CodePage866, charmap.Windows1251} {
		label, err := cp.NewDecoder().String(key)
		if err == nil && strings.EqualFold(label, "Политики маршрутов") {
			return true
		}
	}
	return false
}
