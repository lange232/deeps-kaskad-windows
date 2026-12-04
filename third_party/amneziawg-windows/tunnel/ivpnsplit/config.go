package ivpnsplit

import (
	"fmt"
	"net"
)

const (
	// devicePath is the control device exposed by the IVPN split-tunnel driver.
	devicePath = `\\.\IVPNSPLITTUNNEL`

	// The driver takes these values as DeviceIoControl function codes. They
	// are not wrapped in CTL_CODE.
	ioctlStopAll       = 0x100 // stop splitting and clean up
	ioctlGetState      = 0x200 // 3 bytes out: monitor, splitting, config ok
	ioctlProcMonitor   = 0x300 // start process monitor
	ioctlSeedProcesses = 0x302 // DWORD PID/PPID pairs of running processes
	ioctlStartSplit    = 0x400 // start splitting
	ioctlStopSplit     = 0x401 // stop splitting
	ioctlSetAddresses  = 0x500 // addressConfig, 40 bytes
	ioctlSetImages     = 0x600 // image list blob

	addressConfigSize = 40
	stateSize         = 3
)

// Mode selects what the image list means to the driver.
type Mode uint8

const (
	// ModeExclude keeps the listed applications outside the VPN. Traffic of
	// all other applications uses the tunnel.
	ModeExclude Mode = iota

	// ModeVPNOnly sends only the listed applications through the VPN. The
	// driver receives the public and tunnel addresses swapped in this mode.
	ModeVPNOnly
)

// Config is one split-tunnel configuration.
//
// PublicIPv4 is the address on the regular (non-VPN) interface and
// TunnelIPv4 is the address of the VPN interface. Both are required. The
// IPv6 fields are optional; when they are nil the corresponding fields are
// sent as zero addresses.
type Config struct {
	PublicIPv4 net.IP
	TunnelIPv4 net.IP
	PublicIPv6 net.IP
	TunnelIPv6 net.IP
	Images     []string
	Mode       Mode
}

// State is the driver state returned by ioctlGetState.
type State struct {
	Monitor   bool // process monitor is running
	Splitting bool // splitting is active
	ConfigOK  bool // the configuration was accepted
}

// encodeAddresses builds the 40-byte IPAddrConfig structure:
//
//	IN_ADDR  IPv4Public  (4 bytes)
//	IN_ADDR  IPv4Tunnel  (4 bytes)
//	IN6_ADDR IPv6Public  (16 bytes)
//	IN6_ADDR IPv6Tunnel  (16 bytes)
func (c Config) encodeAddresses() ([addressConfigSize]byte, error) {
	var out [addressConfigSize]byte

	public4, err := ipv4Bytes("public", c.PublicIPv4)
	if err != nil {
		return out, err
	}
	tunnel4, err := ipv4Bytes("tunnel", c.TunnelIPv4)
	if err != nil {
		return out, err
	}
	public6, err := ipv6Bytes("public", c.PublicIPv6)
	if err != nil {
		return out, err
	}
	tunnel6, err := ipv6Bytes("tunnel", c.TunnelIPv6)
	if err != nil {
		return out, err
	}

	switch c.Mode {
	case ModeExclude:
	case ModeVPNOnly:
		// The driver selects the split in the opposite direction when only
		// the listed applications should use the tunnel.
		public4, tunnel4 = tunnel4, public4
		public6, tunnel6 = tunnel6, public6
	default:
		return out, fmt.Errorf("unknown split tunnel mode %d", c.Mode)
	}

	copy(out[0:4], public4)
	copy(out[4:8], tunnel4)
	copy(out[8:24], public6)
	copy(out[24:40], tunnel6)
	return out, nil
}

func ipv4Bytes(name string, ip net.IP) ([]byte, error) {
	if ip == nil {
		return nil, fmt.Errorf("%s IPv4 address is required", name)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, fmt.Errorf("%s address %q is not IPv4", name, ip)
	}
	return ip4, nil
}

func ipv6Bytes(name string, ip net.IP) ([]byte, error) {
	if ip == nil {
		return nil, nil
	}
	if ip.To4() != nil {
		return nil, fmt.Errorf("%s address %q is IPv4, want IPv6", name, ip)
	}
	ip6 := ip.To16()
	if ip6 == nil {
		return nil, fmt.Errorf("%s address %q is not IPv6", name, ip)
	}
	return ip6, nil
}

// stateFromBytes converts the three driver state bytes into a State. The
// layout is monitor, splitting, config ok.
func stateFromBytes(b []byte) (State, error) {
	if len(b) != stateSize {
		return State{}, fmt.Errorf("state has %d bytes, want %d", len(b), stateSize)
	}
	return State{
		Monitor:   b[0] != 0,
		Splitting: b[1] != 0,
		ConfigOK:  b[2] != 0,
	}, nil
}

// StartupConfig satisfies the driver's initial address validation without
// targeting an uplink. Once splitting starts, Session.Block can clear the
// redirect targets without unregistering the callouts.
func StartupConfig(images []string) Config {
	return Config{
		Mode:   ModeVPNOnly,
		Images: images,
		// ModeVPNOnly swaps the fields, so the tunnel field carries the
		// address the driver redirects to.
		TunnelIPv4: net.IPv4(192, 0, 2, 255),
		PublicIPv4: net.IPv4(127, 0, 0, 1),
	}
}
