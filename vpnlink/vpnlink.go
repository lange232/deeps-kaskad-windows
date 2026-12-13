// Package vpnlink decodes the vpn:// share links produced by AmneziaVPN.
// A link carries one or more protocol containers; only the AmneziaWG one can
// be imported, because the client runs AmneziaWG and nothing else.
package vpnlink

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	maxLinkBytes  = 64 << 10
	maxJSONBytes  = 1 << 20
	maxContainers = 16
)

// Kind classifies a parse failure so the interface can explain it.
type Kind int

const (
	KindFormat Kind = iota
	KindTooLarge
	KindNoAmneziaWG
	KindNoConfig
)

// Error is a user-facing parse failure.
type Error struct {
	Kind      Kind
	Protocols []string
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindTooLarge:
		return "the vpn link is too large"
	case KindNoAmneziaWG:
		return fmt.Sprintf("the vpn link has no AmneziaWG container (found: %s)", strings.Join(e.Protocols, ", "))
	case KindNoConfig:
		return "the AmneziaWG container has no configuration"
	default:
		return "the vpn link is damaged"
	}
}

// Result is the importable part of a link.
type Result struct {
	Name   string
	Config string
}

type document struct {
	HostName         string      `json:"hostName"`
	Description      string      `json:"description"`
	DefaultContainer string      `json:"defaultContainer"`
	Containers       []container `json:"containers"`
}

type container struct {
	Container string `json:"container"`
	AWG       *awg   `json:"awg"`
}

type awg struct {
	HostName   string          `json:"hostName"`
	LastConfig json.RawMessage `json:"last_config"`
}

type lastConfig struct {
	HostName string `json:"hostName"`
	Config   string `json:"config"`
}

// Parse decodes a vpn:// link and returns the AmneziaWG tunnel it carries.
func Parse(link string) (Result, error) {
	link = strings.TrimSpace(link)
	if len(link) > maxLinkBytes {
		return Result{}, &Error{Kind: KindTooLarge}
	}
	payload, ok := strings.CutPrefix(link, "vpn://")
	if !ok || payload == "" {
		return Result{}, &Error{Kind: KindFormat}
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	if err != nil {
		return Result{}, &Error{Kind: KindFormat}
	}
	data, err := decompress(raw)
	if err != nil {
		return Result{}, err
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return Result{}, &Error{Kind: KindFormat}
	}
	if len(doc.Containers) > maxContainers {
		return Result{}, &Error{Kind: KindTooLarge}
	}

	protocols := make([]string, 0, len(doc.Containers))
	var chosen *container
	for index := range doc.Containers {
		item := &doc.Containers[index]
		name := strings.ToLower(strings.TrimSpace(item.Container))
		protocols = append(protocols, name)
		if !isAmneziaWG(name) {
			continue
		}
		if chosen == nil || strings.EqualFold(doc.DefaultContainer, item.Container) {
			chosen = item
		}
	}
	if chosen == nil {
		return Result{}, &Error{Kind: KindNoAmneziaWG, Protocols: protocols}
	}
	var config lastConfig
	if chosen.AWG != nil {
		config = lastConfigOf(chosen.AWG.LastConfig)
	}
	if config.Config == "" {
		return Result{}, &Error{Kind: KindNoConfig}
	}

	name := config.HostName
	if name == "" && chosen.AWG != nil {
		name = chosen.AWG.HostName
	}
	if name == "" {
		name = doc.HostName
	}
	if name == "" {
		name = doc.Description
	}
	return Result{Name: name, Config: config.Config}, nil
}

func isAmneziaWG(name string) bool {
	// AmneziaVPN names the container "amneziawg" in older links, "awg" in the
	// compact form and "amnezia-awg2" in newer releases.
	return name == "amneziawg" || name == "awg" || strings.HasPrefix(name, "amnezia-awg")
}

const maxNameLen = 32

// SuggestName turns a host name from the link into a tunnel name and adds a
// numeric suffix while the name is taken. The rules mirror
// conf.TunnelNameIsValid, which cannot be imported on every platform.
func SuggestName(raw string, taken func(string) bool) string {
	base := sanitizeName(raw)
	if base == "" {
		base = "amnezia"
	}
	candidate := base
	for suffix := 2; taken(candidate); suffix++ {
		tail := fmt.Sprintf("-%d", suffix)
		cut := len(base)
		if cut > maxNameLen-len(tail) {
			cut = maxNameLen - len(tail)
		}
		candidate = base[:cut] + tail
	}
	return candidate
}

func sanitizeName(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case strings.ContainsRune("_=+.-", r):
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), ".-")
	if len(name) > maxNameLen {
		name = name[:maxNameLen]
	}
	if reservedName(name) {
		return ""
	}
	return name
}

func reservedName(name string) bool {
	for _, reserved := range []string{"CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9"} {
		if strings.EqualFold(name, reserved) {
			return true
		}
	}
	return false
}

// decompress reads the zlib payload. AmneziaVPN writes a big-endian length
// before the stream; older links may omit it, so both shapes are accepted.
func decompress(raw []byte) ([]byte, error) {
	if len(raw) > 4 {
		if data, err := inflate(raw[4:]); err == nil {
			return data, nil
		}
	}
	data, err := inflate(raw)
	if err != nil {
		return nil, &Error{Kind: KindFormat}
	}
	return data, nil
}

func inflate(payload []byte) ([]byte, error) {
	reader, err := zlib.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxJSONBytes {
		return nil, errors.New("the vpn link expands beyond the limit")
	}
	return data, nil
}

// lastConfigOf accepts the shapes AmneziaVPN has used: a JSON object, a JSON
// string with such an object, or a plain configuration text.
func lastConfigOf(raw json.RawMessage) lastConfig {
	if len(raw) == 0 {
		return lastConfig{}
	}
	var value lastConfig
	if err := json.Unmarshal(raw, &value); err == nil && value.Config != "" {
		return value
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return lastConfig{}
	}
	// The container may hold JSON as a string: decode it before treating the
	// text as a ready configuration.
	if err := json.Unmarshal([]byte(text), &value); err == nil && value.Config != "" {
		return value
	}
	if strings.Contains(text, "[Interface]") {
		return lastConfig{Config: text}
	}
	return lastConfig{}
}
