// Package dashboard holds the rules and JSON views behind the Wails
// dashboard. It deliberately imports neither Wails nor the Windows-only
// manager and conf packages: the Wails host maps the manager and the local
// profile into these plain values, and the rules stay testable on Linux.
package dashboard

import (
	"net/netip"
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
)

// Profile is the part of the local tunnel configuration the dashboard reads.
// The host builds it from conf.Config; tests build it directly.
type Profile struct {
	SinglePeer         bool
	AllowedIPs         []string
	Addresses          []string
	DNS                []string
	SharedSubnets      []string
	Apps               []string
	DisabledApps       []string
	VPNOnly            bool
	AppRoutingDisabled bool
}

// AllowedRoutes is the peer's AllowedIPs list. A profile with anything other
// than exactly one peer is not a tunnel this dashboard can edit safely.
func (profile Profile) AllowedRoutes() []string {
	if !profile.SinglePeer {
		return nil
	}
	return slices.Clone(profile.AllowedIPs)
}

// Split reports whether the profile currently sends only selected prefixes
// through the tunnel.
func (profile Profile) Split() bool {
	routes := profile.AllowedRoutes()
	return len(routes) > 0 && !kaskad.RoutesAreFull(routes)
}

// ServerRoutes lists the addresses that must stay inside the tunnel in split
// mode: the tunnel gateway and the DNS servers. It mirrors the native
// dashboard so both interfaces compute the same route list.
func ServerRoutes(profile Profile, gateway string) []string {
	var routes []string
	if gateway != "" {
		routes = append(routes, strings.TrimSpace(gateway)+"/32")
	} else {
		for _, address := range profile.Addresses {
			if derived := kaskad.TunnelGateway(address); derived != "" {
				routes = append(routes, derived+"/32")
			}
		}
	}
	for _, server := range profile.DNS {
		address, err := netip.ParseAddr(strings.TrimSpace(server))
		if err == nil && address.Is4() {
			routes = append(routes, address.String()+"/32")
		}
	}
	// The gateway is usually also the DNS server; keep the list short. The
	// final AllowedIPs list is normalized again before it is written.
	seen := make(map[string]bool, len(routes))
	unique := routes[:0]
	for _, route := range routes {
		if !seen[route] {
			seen[route] = true
			unique = append(unique, route)
		}
	}
	return unique
}

// ExitLabel describes the exit the panel reports as current, for the summary
// line under the tunnel name.
func ExitLabel(rows []kaskad.Exit) string {
	for _, row := range rows {
		if row.StatusFresh && row.Current != nil && *row.Current {
			if country := CleanText(row.Country); country != "" {
				return CleanText(row.Name) + " · " + country
			}
			return CleanText(row.Name)
		}
	}
	return ""
}

// CleanText collapses whitespace and strips NUL characters from panel text
// before it reaches the HTML view.
func CleanText(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\x00", "")), " ")
}

// ExitStatus turns the panel's three-state health into one token for the
// frontend, which owns the colours and translations.
func ExitStatus(row kaskad.Exit) string {
	switch {
	case !row.StatusFresh || row.Alive == nil:
		return "unknown"
	case !*row.Alive:
		return "down"
	case row.Degraded != nil && *row.Degraded:
		return "degraded"
	default:
		return "alive"
	}
}
