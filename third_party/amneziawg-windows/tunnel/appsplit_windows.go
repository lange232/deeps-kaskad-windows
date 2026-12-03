package tunnel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/firewall"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/ivpnsplit"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	splitDriverService = "AmneziaWGSplitTunnelTest"
	splitDevice        = `\\.\MULLVADSPLITTUNNEL`
	appVPNService      = "DEEPSKASKADAppVPN"
	appVPNDevice       = `\\.\DEEPSKASKADAPPVPN`

	// The signed IVPN split-tunnel driver replaces the test-signed prototype
	// for the "only selected applications" mode. Its image is shipped by the
	// installer; the service is created on first use.
	ivpnSplitService = "DEEPSKASKADAppRoute"
	ivpnSplitImage   = "ivpn-split-tunnel.sys"

	splitInitialize       = 0x80000004 // Buffered ST_SUBLAYER_GUIDS input in win-split-tunnel 1.3.
	splitRegisterProcs    = 0x8000000c
	splitRegisterIPs      = 0x80000010
	splitSetConfiguration = 0x80000018
	splitClear            = 0x80000023
	splitGetState         = 0x80000024
	splitReset            = 0x8000002f
)

var errSplitAddressesUnavailable = errors.New("tunnel and uplink IPv4 addresses are not ready")
var errAppVPNAddressesUnavailable = errors.New("the VPN interface addresses or routes are not ready")

type appSplit struct {
	handle  windows.Handle
	rules   []byte
	tun4    net.IP
	tun6    net.IP
	last    [312]byte
	subnets []netip.Prefix
	vpnOnly bool
	active  bool

	ivpn       *ivpnsplit.Session
	images     []string
	ivpnLast   [40]byte
	ivpnApply  bool
	ivpnUplink net.IP
}

func readSplitPaths(path string, cfg *conf.Config) ([][]uint16, error) {
	if conf.PathIsEncrypted(path) {
		if err := cfg.ValidateAppSelection(); err != nil {
			return nil, err
		}
		if cfg.AppRoutingDisabled {
			return nil, nil
		}
		// All selected applications may be switched off. The VPN-only mode
		// then has no image rules; shared subnets, if any, still engage the
		// driver with an empty image set.
		apps := cfg.ActiveApps()
		paths := make([][]uint16, 0, len(apps))
		for _, path := range apps {
			image, err := splitImagePath(path)
			if err != nil {
				return nil, fmt.Errorf("read executable path %q: %w", path, err)
			}
			paths = append(paths, image)
		}
		return paths, nil
	}
	f, err := os.Open(path + ".exclude.txt")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 64 * 1024
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("app exclusion list exceeds 64 KiB")
	}
	var paths [][]uint16
	for _, line := range strings.Split(string(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})), "\n") {
		path := strings.TrimSpace(line)
		if path == "" {
			continue
		}
		if len(paths) >= conf.MaxExcludedApps {
			return nil, fmt.Errorf("at most %d applications may be excluded", conf.MaxExcludedApps)
		}
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".exe") {
			return nil, fmt.Errorf("exclusion must be an absolute local .exe path: %q", path)
		}
		image, err := splitImagePath(path)
		if err != nil {
			return nil, fmt.Errorf("read executable path %q: %w", path, err)
		}
		paths = append(paths, image)
	}
	if len(paths) == 0 {
		return nil, errors.New("app exclusion list is empty; remove the .exclude.txt file to disable it")
	}
	return paths, nil
}

func readSplitManagementIP(path string) (net.IP, error) {
	data, err := os.ReadFile(path + ".management-ip.txt")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(strings.TrimSpace(string(data)))
	if ip.To4() == nil || !ip.IsPrivate() {
		return nil, errors.New("app split management address must be one private IPv4 address")
	}
	return ip.To4(), nil
}

func splitImagePath(path string) ([]uint16, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	const volumeNameNT = 2
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameNT)
	if err != nil {
		return nil, err
	}
	if n == 0 || n >= uint32(len(buf)) {
		return nil, errors.New("invalid native executable path length")
	}
	return buf[:n], nil
}

// splitDriverConflictError marks a split tunnel driver installed by another
// VPN client, which keeps the service from using the shared device.
type splitDriverConflictError struct{ service string }

func (e *splitDriverConflictError) Error() string {
	return "conflicting service exists: " + e.service
}

func splitDriverRunning(installed bool) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	for _, name := range []string{"MullvadVPN", "mullvad-split-tunnel", "AmneziaVPNSplitTunnel", "AmneziaWGAppSplit"} {
		h, err := windows.OpenService(m.Handle, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
		if err == nil {
			windows.CloseServiceHandle(h)
			return &splitDriverConflictError{service: name}
		}
		if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return err
		}
	}
	name := splitDriverService
	access := uint32(windows.SERVICE_QUERY_STATUS)
	if installed {
		name = "DEEPSKASKADSplit"
		access |= windows.SERVICE_START
	}
	h, err := windows.OpenService(m.Handle, windows.StringToUTF16Ptr(name), access)
	if installed && errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		// MSI owns this fixed path in the protected system drivers directory.
		const image = `\SystemRoot\System32\drivers\DEEPSKASKADSplit.sys`
		sys, e := windows.GetSystemDirectory()
		if e != nil {
			return e
		}
		if _, e = os.Stat(filepath.Join(sys, "drivers", "DEEPSKASKADSplit.sys")); e != nil {
			return fmt.Errorf("locate installed split driver: %w", e)
		}
		h, err = windows.CreateService(m.Handle, windows.StringToUTF16Ptr(name), nil, access, windows.SERVICE_KERNEL_DRIVER, windows.SERVICE_DEMAND_START, windows.SERVICE_ERROR_NORMAL, windows.StringToUTF16Ptr(image), nil, nil, nil, nil, nil)
	}
	if err != nil {
		return fmt.Errorf("open split driver service: %w", err)
	}
	s := mgr.Service{Name: name, Handle: h}
	defer s.Close()
	state, err := s.Query()
	if err != nil {
		return err
	}
	if state.State != svc.Running {
		if installed {
			err := s.Start()
			if errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
				return nil
			}
			return err
		}
		return errors.New("test driver service is not running")
	}
	return nil
}

func appVPNDriverRunning() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	access := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_START)
	h, err := windows.OpenService(m.Handle, windows.StringToUTF16Ptr(appVPNService), access)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		// The MSI installs the image; the service is created on first use.
		const image = `\SystemRoot\System32\drivers\DEEPSKASKADAppVPN.sys`
		sys, e := windows.GetSystemDirectory()
		if e != nil {
			return e
		}
		if _, e = os.Stat(filepath.Join(sys, "drivers", "DEEPSKASKADAppVPN.sys")); e != nil {
			return fmt.Errorf("locate installed experimental VPN-only driver: %w", e)
		}
		h, err = windows.CreateService(m.Handle, windows.StringToUTF16Ptr(appVPNService), nil, access,
			windows.SERVICE_KERNEL_DRIVER, windows.SERVICE_DEMAND_START, windows.SERVICE_ERROR_NORMAL,
			windows.StringToUTF16Ptr(image), nil, nil, nil, nil, nil)
	}
	if err != nil {
		return fmt.Errorf("open experimental VPN-only driver %s: %w", appVPNService, err)
	}
	s := mgr.Service{Name: appVPNService, Handle: h}
	defer s.Close()
	status, err := s.Query()
	if err != nil || status.State == svc.Running {
		return err
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start experimental VPN-only driver: %w", err)
	}
	return nil
}

func openAppSplit(paths [][]uint16, config *conf.Config, installed, vpnOnly bool) (*appSplit, error) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return nil, errors.New("application exclusions require a 64-bit client")
	}
	d := &appSplit{rules: splitConfigBlob(paths), vpnOnly: vpnOnly}
	if vpnOnly {
		subnets := config.EffectiveSharedSubnets()
		if len(subnets) > conf.MaxAppVPNSharedSubnets {
			return nil, fmt.Errorf("experimental app VPN driver supports at most %d shared subnets", conf.MaxAppVPNSharedSubnets)
		}
		for _, value := range subnets {
			prefix, err := netip.ParsePrefix(value)
			if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
				return nil, fmt.Errorf("experimental app VPN requires an IPv4 subnet: %q", value)
			}
			d.subnets = append(d.subnets, prefix.Masked())
		}
	}
	for _, addr := range config.Interface.Addresses {
		target := &d.tun6
		if addr.IP.To4() != nil {
			target = &d.tun4
		}
		if *target != nil {
			return nil, errors.New("driver supports at most one tunnel address per IP family")
		}
		*target = addr.IP
	}
	if d.tun4 == nil {
		return nil, errors.New("the test requires a tunnel IPv4 address")
	}
	if vpnOnly {
		d.images = config.ActiveApps()
		if err := ivpnSplitDriverRunning(); err != nil {
			return nil, err
		}
		session, err := ivpnsplit.Open()
		if err != nil {
			return nil, err
		}
		d.ivpn = session
		return d, nil
	}
	devicePath := splitDevice
	err := splitDriverRunning(installed)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(devicePath), windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	d.handle = h
	state, err := d.state()
	if err == nil && state != 1 {
		err = fmt.Errorf("test driver already initialized (state %d); restart the test driver service", state)
	}
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	sublayers, err := binary.Append(nil, binary.LittleEndian, firewall.SplitTunnelSublayers(vpnOnly))
	if err == nil {
		err = d.command(splitInitialize, sublayers)
	}
	if err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("initialize split tunnel driver (requires 1.3.0.0): %w", err)
	}
	procs, err := splitProcessSnapshot()
	if err == nil {
		err = d.command(splitRegisterProcs, splitProcessBlob(procs))
	}
	if err != nil {
		return nil, errors.Join(err, d.close())
	}
	return d, nil
}

func (d *appSplit) ioctl(code uint32, in, out []byte) (uint32, error) {
	var n uint32
	err := windows.DeviceIoControl(d.handle, code, bytePointer(in), uint32(len(in)), bytePointer(out), uint32(len(out)), &n, nil)
	if err != nil {
		return 0, fmt.Errorf("split driver command %#x: %w", code, err)
	}
	return n, nil
}

func bytePointer(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}

func (d *appSplit) command(code uint32, in []byte) error {
	_, err := d.ioctl(code, in, nil)
	return err
}

func (d *appSplit) state() (uint64, error) {
	var buf [8]byte
	n, err := d.ioctl(splitGetState, nil, buf[:])
	if err != nil {
		return 0, err
	}
	if n != uint32(len(buf)) {
		return 0, errors.New("unexpected split driver state size")
	}
	return binary.LittleEndian.Uint64(buf[:]), nil
}

func (d *appSplit) close() error {
	if d.ivpn != nil {
		err := d.ivpn.Stop()
		d.ivpn.Close()
		d.ivpn = nil
		return err
	}
	return errors.Join(d.suspend(), d.command(splitReset, nil), windows.CloseHandle(d.handle))
}

func (d *appSplit) suspend() error {
	if d.ivpn != nil {
		// Keep the selected applications off the plain uplink while the
		// tunnel addresses are unavailable.
		d.ivpnApply = false
		return d.blockIVPN()
	}
	if !d.active {
		return nil
	}
	if err := d.command(splitClear, nil); err != nil {
		return err
	}
	d.active = false
	return nil
}

func (d *appSplit) refresh(luid winipcfg.LUID) error {
	if d.ivpn != nil {
		return d.refreshIVPN(luid)
	}
	if d.vpnOnly {
		return d.refreshAppVPN(luid)
	}
	ipConfig, err := d.ipConfiguration(luid)
	if err != nil {
		return err
	}
	var addresses [312]byte
	copy(addresses[:], ipConfig[:])
	return d.applyAddresses(addresses)
}

func (d *appSplit) applyAddresses(addresses [312]byte) error {
	if d.ivpn != nil {
		// The signed driver is configured from refresh, once the tunnel
		// addresses are known.
		return nil
	}
	if d.active && d.last == addresses {
		return nil
	}
	n := 40
	if d.vpnOnly {
		n = 48
		if len(d.subnets) != 0 {
			n = len(addresses)
		}
	}
	if err := d.command(splitRegisterIPs, addresses[:n]); err != nil {
		return err
	}
	if !d.active {
		if err := d.command(splitSetConfiguration, d.rules); err != nil {
			return err
		}
		d.active = true
	}
	state, err := d.state()
	if err != nil {
		return err
	}
	if state != 4 {
		return fmt.Errorf("split driver failed to engage (state %d)", state)
	}
	d.last = addresses
	return nil
}

func (d *appSplit) refreshAppVPN(luid winipcfg.LUID) error {
	addresses := appVPNAddressRequest(luid, d.subnets)
	v4, err4 := preferredAppVPNAddress(luid, windows.AF_INET, d.tun4)
	v6, err6 := preferredAppVPNAddress(luid, windows.AF_INET6, d.tun6)
	copy(addresses[:4], v4)
	copy(addresses[8:24], v6)
	if err := d.applyAddresses(addresses); err != nil {
		return err
	}
	if err4 != nil || err6 != nil {
		return errors.Join(errAppVPNAddressesUnavailable, err4, err6)
	}
	return nil
}

func preferredAppVPNAddress(luid winipcfg.LUID, family winipcfg.AddressFamily, ip net.IP) ([]byte, error) {
	if ip == nil {
		return nil, nil
	}
	route := appVPNDefaultRoute(family)
	if _, err := luid.Route(route.Destination, route.NextHop); err != nil {
		return nil, fmt.Errorf("VPN default route for %s: %w", ip, err)
	}
	rows, err := winipcfg.GetUnicastIPAddressTable(family)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.InterfaceLUID == luid && row.DadState == winipcfg.DadStatePreferred && row.Address.IP().Equal(ip) {
			return splitIPBytes(ip, family), nil
		}
	}
	return nil, fmt.Errorf("VPN address %s is not preferred", ip)
}

func (d *appSplit) ipConfiguration(luid winipcfg.LUID) ([40]byte, error) {
	var out [40]byte
	for _, f := range []struct {
		family winipcfg.AddressFamily
		tun    net.IP
		t, u   []byte
	}{
		{windows.AF_INET, d.tun4, out[:4], out[4:8]},
		{windows.AF_INET6, d.tun6, out[8:24], out[24:40]},
	} {
		uplink, _, err := defaultUplink(f.family, luid)
		if err != nil {
			return out, err
		}
		rows, err := winipcfg.GetUnicastIPAddressTable(f.family)
		if err != nil {
			return out, err
		}
		var foundTun, foundUplink bool
		for _, row := range rows {
			if row.DadState != winipcfg.DadStatePreferred {
				continue
			}
			ip := row.Address.IP()
			if row.InterfaceLUID == luid && ip.Equal(f.tun) {
				foundTun = true
				copy(f.t, splitIPBytes(ip, f.family))
			}
			if uplink != 0 && row.InterfaceLUID == uplink && !foundUplink && !row.SkipAsSource && ip.IsGlobalUnicast() {
				foundUplink = true
				copy(f.u, splitIPBytes(ip, f.family))
			}
		}
		if (f.tun != nil && !foundTun) || (f.family == windows.AF_INET && !foundUplink) {
			return out, errSplitAddressesUnavailable
		}
	}
	return out, nil
}

func splitIPBytes(ip net.IP, family winipcfg.AddressFamily) []byte {
	if family == windows.AF_INET {
		return ip.To4()
	}
	return ip.To16()
}

func splitProcessSnapshot() ([]splitProcess, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, err
	}
	var procs []splitProcess
	times := make(map[uint32]int64)
	buf := make([]uint16, 32768)
	for {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err == nil {
			p := splitProcess{pid: entry.ProcessID, parent: entry.ParentProcessID}
			var created, exit, kernel, user windows.Filetime
			if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) == nil {
				times[p.pid] = splitFiletime(created)
			}
			n := uint32(len(buf))
			const processNameNative = 1
			if windows.QueryFullProcessImageName(h, processNameNative, &buf[0], &n) == nil && n < uint32(len(buf)) {
				p.image = append([]uint16(nil), buf[:n]...)
			}
			windows.CloseHandle(h)
			procs = append(procs, p)
		}
		if err = windows.Process32Next(snapshot, &entry); errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	for i := range procs {
		p := &procs[i]
		if parent := times[p.parent]; parent == 0 || parent >= times[p.pid] {
			p.parent = 0
		}
	}
	if len(procs) == 0 {
		return nil, errors.New("empty split driver process snapshot")
	}
	return procs, nil
}

func splitFiletime(t windows.Filetime) int64 {
	return int64(t.HighDateTime)<<32 | int64(t.LowDateTime)
}

// ivpnSplitDriverRunning starts the signed split-tunnel driver shipped by the
// installer, creating its service on first use.
func ivpnSplitDriverRunning() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	access := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_START)
	name := windows.StringToUTF16Ptr(ivpnSplitService)
	h, err := windows.OpenService(m.Handle, name, access)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		sys, e := windows.GetSystemDirectory()
		if e != nil {
			return e
		}
		if _, e = os.Stat(filepath.Join(sys, "drivers", ivpnSplitImage)); e != nil {
			return fmt.Errorf("locate the installed application routing driver: %w", e)
		}
		image := windows.StringToUTF16Ptr(`\SystemRoot\System32\drivers\` + ivpnSplitImage)
		h, err = windows.CreateService(m.Handle, name, nil, access,
			windows.SERVICE_KERNEL_DRIVER, windows.SERVICE_DEMAND_START, windows.SERVICE_ERROR_NORMAL,
			image, nil, nil, nil, nil, nil)
	}
	if err != nil {
		return fmt.Errorf("open application routing driver service: %w", err)
	}
	s := mgr.Service{Name: ivpnSplitService, Handle: h}
	defer s.Close()
	status, err := s.Query()
	if err != nil || status.State == svc.Running {
		return err
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start application routing driver: %w", err)
	}
	return nil
}

// refreshIVPN configures the signed driver so that only the selected
// applications use the tunnel. Shared subnets stay a routing concern.
func (d *appSplit) refreshIVPN(luid winipcfg.LUID) error {
	addresses, err := d.ipConfiguration(luid)
	if err != nil {
		if errors.Is(err, errSplitAddressesUnavailable) {
			// The caller retries this until the tunnel addresses settle.
			// Meanwhile the selected applications must not fall back to the
			// plain uplink.
			return errors.Join(errAppVPNAddressesUnavailable, err, d.blockIVPN())
		}
		return err
	}
	if d.ivpnApply && d.ivpnLast == addresses {
		return nil
	}
	cfg := ivpnsplit.Config{
		Mode:       ivpnsplit.ModeVPNOnly,
		Images:     d.images,
		TunnelIPv4: net.IP(addresses[0:4]),
		PublicIPv4: net.IP(addresses[4:8]),
		TunnelIPv6: net.IP(addresses[8:24]),
		PublicIPv6: net.IP(addresses[24:40]),
	}
	if err := d.ivpn.Apply(cfg); err != nil {
		return err
	}
	d.ivpnUplink = net.IP(addresses[4:8])
	d.ivpnLast = addresses
	d.ivpnApply = true
	return nil
}

// blockIVPN points the selected applications at a reserved dead address, the
// way the IVPN client does when the tunnel is not usable. Traffic then fails
// instead of leaving through the ordinary interface.
func (d *appSplit) blockIVPN() error {
	if d.ivpn == nil {
		return nil
	}
	uplink := d.ivpnUplink
	if uplink == nil {
		uplink = net.IPv4(127, 0, 0, 1)
	}
	return d.ivpn.Apply(ivpnsplit.Config{
		Mode:       ivpnsplit.ModeVPNOnly,
		Images:     d.images,
		TunnelIPv4: uplink,
		PublicIPv4: net.IPv4(192, 0, 2, 255),
	})
}
