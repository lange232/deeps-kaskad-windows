package dashboard

import (
	"slices"

	"deepskaskad/windows/kaskad"
)

// Problem kinds let the frontend highlight distinct failures. Messages are
// already localized by the host.
const (
	KindIdentity         = "identity-changed"
	KindBusy             = "tunnel-busy"
	KindPanelUnreachable = "panel-unreachable"
	KindPanel            = "panel-error"
	KindDriverMissing    = "driver-missing"
	KindAdminRequired    = "admin-required"
	KindProfileMissing   = "profile-missing"
	KindInvalid          = "invalid-input"
	KindTunnel           = "tunnel-error"
	KindStorage          = "storage-error"
)

// Problem is one user-visible failure.
type Problem struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// State is the single JSON document the dashboard polls. Every endpoint
// returns it, so the frontend never merges partial responses.
type State struct {
	Revision uint64 `json:"revision"`
	Language string `json:"language"`
	Version  string `json:"version"`
	// PanelVersion is the release of the panel this account talks to.
	PanelVersion string `json:"panelVersion,omitempty"`
	// PanelRoute is "tunnel" or "public": the address currently used to reach
	// the panel. Empty when no session is open.
	PanelRoute string `json:"panelRoute,omitempty"`
	Mode       string `json:"mode"`
	SignedIn   bool   `json:"signedIn"`
	Email      string `json:"email,omitempty"`
	Server     string `json:"server,omitempty"`
	ExpiresAt  int64  `json:"expiresAt,omitempty"`
	IsAdmin    bool   `json:"isAdmin"`
	Busy       string `json:"busy,omitempty"`
	UpdateTag  string `json:"updateTag,omitempty"`

	Primary  Primary   `json:"primary"`
	Tunnels  []Tunnel  `json:"tunnels"`
	Problems []Problem `json:"problems,omitempty"`

	TunnelTraffic map[string]TunnelTraffic `json:"tunnelTraffic,omitempty"`

	Exits   ExitsSection   `json:"exits"`
	Subnets SubnetsSection `json:"subnets"`
	Routes  RoutesSection  `json:"routes"`
	Apps    AppsSection    `json:"apps"`

	Advanced Advanced `json:"advanced"`
}

// Primary is the tunnel the dashboard connects and disconnects.
type Primary struct {
	// Name is the resolved local profile name, empty when it is unavailable.
	Name string `json:"name"`
	// Selected is the name saved in the settings.
	Selected string `json:"selected"`
	// ProfileKey is the public key of the selected profile.
	ProfileKey string `json:"profileKey,omitempty"`
	// Source is "panel" or "local".
	Source string `json:"source"`
	// State is connected, connecting, disconnecting, disconnected or unknown.
	State string `json:"state"`
	// Failed reports a failure from the tunnel service, independent of its state.
	Failed bool `json:"failed,omitempty"`
	// Available reports that the configured profile exists locally.
	Available bool `json:"available"`
	Loading   bool `json:"loading,omitempty"`
	// AdminRequired reports that applying changes needs an elevated client.
	AdminRequired bool `json:"adminRequired"`
	// Enabled reports the panel profile's server-side switch.
	Enabled bool `json:"enabled"`
	// ExitSummary is the current panel exit, when known.
	ExitSummary string `json:"exitSummary,omitempty"`
	// Handshake is the last handshake time in Unix seconds.
	Handshake int64 `json:"handshake,omitempty"`
	// Note is a localized explanation for a disabled connect button.
	Note string `json:"note,omitempty"`
}

// TunnelTraffic reports the latest counters for a running local tunnel.
// The sample may be absent when reading its counters failed.
type TunnelTraffic struct {
	ProfileKey string         `json:"profileKey,omitempty"`
	Sample     *TrafficSample `json:"sample,omitempty"`
}

// TrafficSample contains cumulative byte counters and the monotonic sample time.
type TrafficSample struct {
	At      int64  `json:"at"`
	RxBytes uint64 `json:"rxBytes"`
	TxBytes uint64 `json:"txBytes"`
}

// Tunnel is one local profile in the primary-tunnel selector and the sidebar.
type Tunnel struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Failed bool   `json:"failed,omitempty"`
	// Own marks this PC's panel profile.
	Own bool `json:"own,omitempty"`
	// Primary marks the profile the dashboard connects.
	Primary bool `json:"primary,omitempty"`
}

// Section is the shared part of every dashboard section.
type Section struct {
	Available bool `json:"available"`
	Loaded    bool `json:"loaded"`
	// Editable reports that switches and editors may change the draft.
	Editable bool     `json:"editable"`
	Dirty    bool     `json:"dirty"`
	CanApply bool     `json:"canApply"`
	Error    *Problem `json:"error,omitempty"`
}

// ExitsSection lists the panel's internet exits.
type ExitsSection struct {
	Section
	Rows []Exit `json:"rows"`
}

// Exit is one internet exit. Status and pin are tokens the frontend colours
// and translates.
type Exit struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Country string   `json:"country,omitempty"`
	Status  string   `json:"status"`
	RTTMS   *float64 `json:"rttMs,omitempty"`
	Current bool     `json:"current"`
	// Pin is none, pinned, willPin or willUnpin.
	Pin string `json:"pin"`
}

// SubnetsSection lists the panel subnets.
type SubnetsSection struct {
	Section
	Rows []Subnet `json:"rows"`
}

// Subnet is one panel subnet with its pending switch state.
type Subnet struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Routes  string `json:"routes"`
	Enabled bool   `json:"enabled"`
	Changed bool   `json:"changed"`
}

// RoutesSection lists the split-tunnelling selection and the editor catalogue.
type RoutesSection struct {
	Section
	Full    bool         `json:"full"`
	Rows    []Route      `json:"rows"`
	Catalog RouteCatalog `json:"catalog"`
}

// Route is one row of the applied route selection.
type Route struct {
	// Kind is full, preset or custom.
	Kind string `json:"kind"`
	// Name is empty for the full-tunnel row; the frontend localizes it.
	Name        string   `json:"name,omitempty"`
	CIDRs       []string `json:"cidrs,omitempty"`
	PrefixCount int      `json:"prefixCount,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	PresetID    string   `json:"presetId,omitempty"`
	Index       int      `json:"index,omitempty"`
	Enabled     bool     `json:"enabled"`
	ShareApps   bool     `json:"shareApps,omitempty"`
	Unavailable bool     `json:"unavailable,omitempty"`
}

// RouteCatalog is what the HTML route editor needs.
type RouteCatalog struct {
	Loaded  bool          `json:"loaded"`
	Stale   bool          `json:"stale"`
	Presets []Preset      `json:"presets"`
	Custom  []CustomRoute `json:"custom"`
}

// Preset is one curated prefix set from the panel.
type Preset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	PrefixCount int    `json:"prefixCount"`
	Visible     bool   `json:"visible"`
	Available   bool   `json:"available"`
}

// CustomRoute is one user-defined route group.
type CustomRoute struct {
	Index     int      `json:"index"`
	Name      string   `json:"name"`
	Icon      string   `json:"icon"`
	CIDRs     []string `json:"cidrs"`
	Disabled  bool     `json:"disabled"`
	ShareApps bool     `json:"shareApps"`
}

// AppsSection lists the application routing selection.
type AppsSection struct {
	Section
	// RoutingEnabled is the "Enable app routing" switch.
	RoutingEnabled bool `json:"routingEnabled"`
	// VPNOnly is the experimental "only selected apps use VPN" switch.
	VPNOnly bool `json:"vpnOnly"`
	// VPNOnlyAvailable reports that this PC can use the VPN-only mode.
	VPNOnlyAvailable bool  `json:"vpnOnlyAvailable"`
	CanApplyLive     bool  `json:"canApplyLive"`
	CanAdd           bool  `json:"canAdd"`
	Rows             []App `json:"rows"`
	// Groups is the display order of the local application groups.
	Groups []Group `json:"groups"`
}

// Group is one named set of applications.
type Group struct {
	Name string `json:"name"`
}

// App is one selected executable.
type App struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Changed bool   `json:"changed"`
	// Group is the owning group name, empty when the application is ungrouped.
	Group string `json:"group,omitempty"`
}

// BuildExits decorates the exit draft for display. The current-exit marker is
// only shown while the tunnel is connected, matching the native list.
func BuildExits(draft kaskad.ExitDraft, tunnelStarted bool) []Exit {
	rows := make([]Exit, 0, len(draft.Rows))
	for _, row := range draft.Rows {
		pin := "none"
		switch {
		case draft.Pin == row.ID && draft.PinChanged():
			pin = "willPin"
		case draft.Pin == row.ID:
			pin = "pinned"
		case draft.SavedPin() == row.ID && draft.PinChanged():
			pin = "willUnpin"
		}
		rows = append(rows, Exit{
			ID:      row.ID,
			Name:    CleanText(row.Name),
			Country: CleanText(row.Country),
			Status:  ExitStatus(row),
			RTTMS:   row.RTTMS,
			Current: tunnelStarted && row.StatusFresh && row.Current != nil && *row.Current,
			Pin:     pin,
		})
	}
	return rows
}

// BuildSubnets decorates the subnet draft for display.
func BuildSubnets(draft kaskad.SubnetDraft) []Subnet {
	rows := make([]Subnet, 0, len(draft.Rows))
	for _, row := range draft.Rows {
		enabled := draft.Enabled(row)
		rows = append(rows, Subnet{
			ID:      row.ID,
			Name:    CleanText(row.Name),
			Routes:  CleanText(row.Routes),
			Enabled: enabled,
			Changed: enabled != row.Enabled,
		})
	}
	return rows
}

// BuildRoutes decorates the route selection for the list and the editor.
func BuildRoutes(selection kaskad.RouteSelection, presets []kaskad.RoutePreset) ([]Route, RouteCatalog) {
	rows := []Route{{Kind: "full", Enabled: !selection.Split}}
	known := make(map[string]kaskad.RoutePreset, len(presets))
	for _, preset := range presets {
		known[preset.ID] = preset
	}
	for _, id := range selection.VisiblePresets() {
		row := Route{Kind: "preset", PresetID: id, Name: id, Unavailable: true}
		if preset, ok := known[id]; ok {
			row.Name = CleanText(preset.Name)
			row.PrefixCount = len(preset.CIDRs)
			row.Icon = DefaultRouteIcon
			row.Unavailable = false
		}
		row.Enabled = slices.Contains(selection.Presets, id)
		rows = append(rows, row)
	}
	for index, custom := range selection.Custom {
		icon := custom.Icon
		if !slices.Contains(RouteIconIDs, icon) {
			icon = DefaultRouteIcon
		}
		rows = append(rows, Route{
			Kind:        "custom",
			Name:        CleanText(custom.Name),
			CIDRs:       slices.Clone(custom.CIDRs),
			PrefixCount: len(custom.CIDRs),
			Icon:        icon,
			Index:       index,
			Enabled:     !custom.Disabled,
			ShareApps:   custom.ShareApps,
		})
	}

	catalog := RouteCatalog{Loaded: len(presets) > 0}
	visible := selection.VisiblePresets()
	for _, preset := range presets {
		catalog.Presets = append(catalog.Presets, Preset{
			ID:          preset.ID,
			Name:        CleanText(preset.Name),
			Description: CleanText(preset.Description),
			PrefixCount: len(preset.CIDRs),
			Visible:     slices.Contains(visible, preset.ID),
			Available:   true,
		})
	}
	for _, id := range selection.ConfiguredPresets() {
		if _, ok := known[id]; ok {
			continue
		}
		catalog.Presets = append(catalog.Presets, Preset{
			ID:        id,
			Name:      id,
			Visible:   slices.Contains(visible, id),
			Available: false,
		})
	}
	for index, custom := range selection.Custom {
		icon := custom.Icon
		if !slices.Contains(RouteIconIDs, icon) {
			icon = DefaultRouteIcon
		}
		catalog.Custom = append(catalog.Custom, CustomRoute{
			Index:     index,
			Name:      CleanText(custom.Name),
			Icon:      icon,
			CIDRs:     slices.Clone(custom.CIDRs),
			Disabled:  custom.Disabled,
			ShareApps: custom.ShareApps,
		})
	}
	return rows, catalog
}

// BuildApps decorates the application draft for display.
func BuildApps(draft AppsDraft, groups []kaskad.AppGroup) []App {
	paths := draft.Paths()
	rows := make([]App, 0, len(paths))
	for _, path := range paths {
		rows = append(rows, App{
			Path:    path,
			Name:    AppName(path),
			Enabled: draft.Enabled(path),
			Changed: draft.RowChanged(path),
			Group:   GroupOf(groups, path),
		})
	}
	return rows
}
