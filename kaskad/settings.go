package kaskad

import "strings"

// Settings is the locally stored client state: the panel session, this PC's
// panel configuration, the chosen primary tunnel and the split-tunnelling
// choices. The type lives outside the Windows-only file so the dashboard rules
// can be compiled and tested on every platform; reading and writing the
// encrypted registry value remains platform specific.
type Settings struct {
	Server    string
	Email     string
	Token     string
	ExpiresAt int64
	DeviceID  string
	OwnConfig Config

	// AppGroups organizes the application selection in the dashboard. Groups
	// are local UI state; routing still comes from the profile's app list. The
	// map key is the local profile identity, so groups follow the profile.
	AppGroups map[string][]AppGroup

	// Split tunneling is a local choice: the panel serves route presets but
	// routes nothing itself. RouteConfigID guards the selection against
	// another account or another server configuration.
	RouteConfigID       int
	RouteSelection      RouteSelection
	RouteOriginalIP     []string
	SubnetRouteConfigID int
	SubnetManagedRoutes []string
	PendingSubnetRoutes *SubnetRouteUpdate `json:",omitempty"`
	// OwnTunnelName is the last local profile name matched to this PC's
	// panel configuration, so a renamed tunnel is still found.
	OwnTunnelName string
	OwnTunnelKey  string

	MainTunnelSource string
	MainTunnelName   string
	MainTunnelKey    string

	// PanelPins remembers the certificate key of each in-tunnel panel address,
	// keyed by PanelPinKey(server, gateway). The panel is reached by gateway IP
	// where a public certificate names only the domain, so the pinned key is
	// the trust anchor once the tunnel has authenticated the server.
	PanelPins map[string]string
}

// SubnetRouteUpdate records the intended ownership before the service writes
// the profile. Only a matching profile can adopt the new ownership on retry.
type SubnetRouteUpdate struct {
	ConfigID int
	Key      string
	Routes   []string
	Shared   []string
	Owned    []string
}

// MatchesOwnTunnel requires a verified key even when the name is unchanged.
func (s Settings) MatchesOwnTunnel(name, key string) bool {
	return name != "" && key != "" && strings.EqualFold(s.OwnTunnelName, name) && s.OwnTunnelKey == key
}

// AppGroup is a named set of executables shown as one unit in the dashboard.
type AppGroup struct {
	Name string   `json:"name"`
	Apps []string `json:"apps"`
}
