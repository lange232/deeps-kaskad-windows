package kaskad

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// MaxRoutePrefixes caps a computed split-tunnel route list. The panel caps
// each preset at 4096 prefixes; the same limit keeps the local profile and
// the tunnel service responsive.
const MaxRoutePrefixes = 4096

// ProxyPrefix returns the /32 host prefix of the panel's SOCKS5 proxy when the
// configuration has it enabled, or "". The proxy port is not part of the API
// and routing does not need it. Gateway is the panel address inside the client
// network; when the panel does not send it, the tunnel address identifies the
// same /24.
func (c Config) ProxyPrefix(tunnelAddresses []string) string {
	if !c.Socks {
		return ""
	}
	host := strings.TrimSpace(c.Gateway)
	if host == "" {
		for _, address := range tunnelAddresses {
			if host = TunnelGateway(address); host != "" {
				break
			}
		}
	}
	address, err := netip.ParseAddr(host)
	if err != nil || !address.Is4() {
		return ""
	}
	return address.String() + "/32"
}

// TunnelGateway returns the first host of the /24 that contains the client's
// tunnel address. The panel serves clients from a /24 (10.80.0.0/24 by
// default) with the server at the first host, and the generated profile only
// carries the client's /32 address.
func TunnelGateway(address string) string {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !ip.Is4() {
		return ""
	}
	raw := ip.As4()
	raw[3] = 1
	return netip.AddrFrom4(raw).String()
}

// RoutesAreFull reports whether the list is a full IPv4 tunnel: either the
// default route or the 0.0.0.0/1 + 128.0.0.0/1 pair the client writes when
// untunneled traffic is not blocked.
func RoutesAreFull(allowed []string) bool {
	set := make(map[string]bool, len(allowed))
	for _, cidr := range allowed {
		set[strings.TrimSpace(cidr)] = true
	}
	return set["0.0.0.0/0"] || set["0.0.0.0/1"] && set["128.0.0.0/1"]
}

// OriginalRoutes picks the route list to restore when the user leaves split
// mode. A stored list wins; otherwise only a full-tunnel profile is trusted,
// because a current split list is not the original.
func OriginalRoutes(stored, current []string) []string {
	if len(stored) > 0 {
		return stored
	}
	if RoutesAreFull(current) {
		return current
	}
	return nil
}

// NamedRoute is a user-defined route group. Its name and icon are local: the
// panel does not know about them.
type NamedRoute struct {
	Name string `json:"name"`
	Icon string `json:"icon"`
	// Disabled keeps the group in the list but out of AllowedIPs. It is
	// stored inverted so routes saved before the switch stayed enabled.
	Disabled  bool     `json:"disabled,omitempty"`
	ShareApps bool     `json:"share_apps,omitempty"`
	CIDRs     []string `json:"cidrs"`
}

// RouteSelection is the client's own split-tunneling choice. Split replaces
// the profile's default route with the selected prefixes. The panel never
// sees this selection: it keeps routing whatever the client sends.
type RouteSelection struct {
	Split           bool     `json:"split"`
	Presets         []string `json:"presets"`
	DisabledPresets []string `json:"disabled_presets,omitempty"`
	// HiddenPresets are kept in the profile but are not shown on the main
	// screen and do not contribute routes. They are always disabled.
	HiddenPresets []string     `json:"hidden_presets,omitempty"`
	Custom        []NamedRoute `json:"custom"`
}

// SharedAppRoutes returns the explicitly shared custom groups, regardless of
// whether AllowedIPs is set to the full tunnel or to selected routes.
func (s RouteSelection) SharedAppRoutes() ([]string, error) {
	var prefixes []string
	for _, route := range s.Custom {
		if !route.Disabled && route.ShareApps {
			prefixes = append(prefixes, route.CIDRs...)
		}
	}
	return NormalizeCIDRs(prefixes)
}

// VisiblePresets are the presets shown on the main screen. Their switches
// choose whether they contribute routes.
func (s RouteSelection) VisiblePresets() []string {
	ids := append(slices.Clone(s.Presets), s.DisabledPresets...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// ConfiguredPresets includes hidden groups so the editor can show them again
// without reopening the catalogue.
func (s RouteSelection) ConfiguredPresets() []string {
	ids := append(slices.Clone(s.Presets), s.DisabledPresets...)
	ids = append(ids, s.HiddenPresets...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// WithVisiblePresets applies the editor's visibility checkboxes. Visible
// presets keep their switch state; newly shown presets start disabled;
// unshown presets become hidden and therefore stop contributing routes.
func (s RouteSelection) WithVisiblePresets(visible []string) RouteSelection {
	out := s
	out.Presets, out.DisabledPresets, out.HiddenPresets = nil, nil, nil
	shown := make(map[string]bool, len(visible))
	for _, id := range visible {
		id = strings.TrimSpace(id)
		if id == "" || shown[id] {
			continue
		}
		shown[id] = true
		switch {
		case slices.Contains(s.Presets, id):
			out.Presets = append(out.Presets, id)
		case slices.Contains(s.DisabledPresets, id):
			out.DisabledPresets = append(out.DisabledPresets, id)
		default:
			out.DisabledPresets = append(out.DisabledPresets, id)
		}
	}
	for _, id := range s.ConfiguredPresets() {
		if !shown[id] {
			out.HiddenPresets = append(out.HiddenPresets, id)
		}
	}
	slices.Sort(out.Presets)
	slices.Sort(out.DisabledPresets)
	slices.Sort(out.HiddenPresets)
	return out
}

func (s *RouteSelection) TogglePreset(id string) {
	if i := slices.Index(s.Presets, id); i >= 0 {
		s.Presets = slices.Delete(s.Presets, i, i+1)
		s.DisabledPresets = append(s.DisabledPresets, id)
		return
	}
	if i := slices.Index(s.DisabledPresets, id); i >= 0 {
		s.DisabledPresets = slices.Delete(s.DisabledPresets, i, i+1)
		s.Presets = append(s.Presets, id)
	}
}

// ErrNoRoutes reports an empty split selection: nothing would go through the
// VPN. Callers may allow it when enabled subnets still supply routes.
var ErrNoRoutes = errors.New("no routes are selected")

// AllowedIPs computes the IPv4 prefixes for the profile's AllowedIPs from the
// selected presets and custom groups. Unknown preset ids are an error: a
// silently shrunk route list would send traffic outside the tunnel.
func (s RouteSelection) AllowedIPs(presets []RoutePreset) ([]string, error) {
	if unknown := s.MissingPresets(presets); len(unknown) > 0 {
		return nil, fmt.Errorf("route presets are no longer available: %s", strings.Join(unknown, ", "))
	}
	values := make([]string, 0, len(s.Presets)*64)
	for _, preset := range presets {
		if slices.Contains(s.Presets, preset.ID) {
			values = append(values, preset.CIDRs...)
		}
	}
	for _, route := range s.Custom {
		if !route.Disabled {
			values = append(values, route.CIDRs...)
		}
	}
	routes, err := NormalizeCIDRs(values)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, ErrNoRoutes
	}
	return routes, nil
}

// MissingPresets keeps unavailable selections visible until the user clears them.
func (s RouteSelection) MissingPresets(presets []RoutePreset) []string {
	available := make(map[string]bool, len(presets))
	for _, preset := range presets {
		available[preset.ID] = true
	}
	var unknown []string
	for _, id := range s.Presets {
		if !available[id] {
			unknown = append(unknown, id)
		}
	}
	return unknown
}

// ParseCIDRList accepts a pasted WireGuard-style list: prefixes separated by
// commas, semicolons, spaces or newlines, with an optional "AllowedIPs ="
// prefix per line, "AllowedIPs=" without spaces and # comments. A bare IPv4
// address becomes a /32 prefix.
func ParseCIDRList(text string) ([]string, error) {
	var values []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if cut := strings.IndexByte(line, '#'); cut >= 0 {
			line = line[:cut]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) >= len("allowedips") && strings.EqualFold(line[:len("allowedips")], "allowedips") {
			line = strings.TrimSpace(line[len("allowedips"):])
			line = strings.TrimSpace(strings.TrimPrefix(line, "="))
		}
		for _, part := range strings.FieldsFunc(line, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t'
		}) {
			if part == "" {
				continue
			}
			if _, err := netip.ParsePrefix(part); err != nil {
				if address, addrErr := netip.ParseAddr(part); addrErr == nil && address.Is4() {
					part = address.String() + "/32"
				}
			}
			values = append(values, part)
		}
	}
	return NormalizeCIDRs(values)
}

// AllowedIPsWith adds routes that must stay in the tunnel even though the
// user did not select them, such as the tunnel's DNS server (the server's
// address inside the tunnel).
func (s RouteSelection) AllowedIPsWith(presets []RoutePreset, required []string) ([]string, error) {
	routes, err := s.AllowedIPs(presets)
	if err != nil {
		return nil, err
	}
	if len(required) == 0 {
		return routes, nil
	}
	return NormalizeCIDRs(append(routes, required...))
}

// NormalizeCIDRs validates, deduplicates and collapses IPv4 prefixes into the
// shortest equivalent list. The default route is never allowed: a split
// tunnel must not silently become a full tunnel.
func NormalizeCIDRs(values []string) ([]string, error) {
	type span struct{ first, last uint64 }
	spans := make([]span, 0, len(values))
	for _, value := range values {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q", value)
		}
		if !prefix.Addr().Is4() {
			return nil, fmt.Errorf("only IPv4 prefixes are allowed: %q", value)
		}
		if prefix.Bits() == 0 {
			return nil, errors.New("the default route 0.0.0.0/0 is not allowed")
		}
		prefix = prefix.Masked()
		address := prefix.Addr().As4()
		first := binary.BigEndian.Uint32(address[:])
		size := uint64(1) << (32 - prefix.Bits())
		spans = append(spans, span{first: uint64(first), last: uint64(first) + size - 1})
	}
	slices.SortFunc(spans, func(a, b span) int {
		if a.first != b.first {
			if a.first < b.first {
				return -1
			}
			return 1
		}
		switch {
		case a.last < b.last:
			return -1
		case a.last > b.last:
			return 1
		}
		return 0
	})
	merged := spans[:0]
	for _, current := range spans {
		if n := len(merged); n > 0 && current.first <= merged[n-1].last+1 {
			merged[n-1].last = max(merged[n-1].last, current.last)
			continue
		}
		merged = append(merged, current)
	}
	var routes []string
	for _, span := range merged {
		if span.first == 0 && span.last == 1<<32-1 {
			return nil, errors.New("the selected routes cover the whole IPv4 space; use the full tunnel instead")
		}
		routes = append(routes, spanPrefixes(span.first, span.last)...)
		if len(routes) > MaxRoutePrefixes {
			return nil, fmt.Errorf("more than %d route prefixes", MaxRoutePrefixes)
		}
	}
	return routes, nil
}

// spanPrefixes turns an address range into the shortest list of covering
// prefixes, ascending.
func spanPrefixes(first, last uint64) []string {
	var routes []string
	for first <= last {
		size := first & -first
		if size == 0 {
			size = 1 << 32
		}
		for size > last-first+1 {
			size >>= 1
		}
		prefixLen := 32
		for v := size; v > 1; v >>= 1 {
			prefixLen--
		}
		var block [4]byte
		binary.BigEndian.PutUint32(block[:], uint32(first))
		routes = append(routes, netip.PrefixFrom(netip.AddrFrom4(block), prefixLen).String())
		first += size
	}
	return routes
}
