package kaskad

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

	// Split tunneling is a local choice: the panel serves route presets but
	// routes nothing itself. RouteConfigID guards the selection against
	// another account or another server configuration.
	RouteConfigID       int
	RouteSelection      RouteSelection
	RouteOriginalIP     []string
	SubnetRouteConfigID int
	SubnetManagedRoutes []string
	// OwnTunnelName is the last local profile name matched to this PC's
	// panel configuration, so a renamed tunnel is still found.
	OwnTunnelName string
	OwnTunnelKey  string

	MainTunnelSource string
	MainTunnelName   string
	MainTunnelKey    string
}
