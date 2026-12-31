package tunnel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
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
	// The signed IVPN split-tunnel driver replaces the test-signed prototype
	// for the "only selected applications" mode. Its image is shipped by the
	// installer; the service is created on first use.
	ivpnSplitService = "DEEPSKASKADAppRoute"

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
	handle     windows.Handle
	rules      []byte
	tun4       net.IP
	tun6       net.IP
	last       [40]byte
	vpnOnly    bool
	active     bool
	excluded   []string
	udpUplink  winipcfg.LUID
	udpUplink6 winipcfg.LUID
	udpRules   *firewall.AppVPNRules
	udpRetry   firewall.UDPPolicyRetry

	ivpn        *ivpnsplit.Session
	ivpnBlocked bool
}

type splitPath struct {
	path  string
	image []uint16
}

func readSplitPaths(path string, cfg *conf.Config) ([]splitPath, error) {
	if conf.PathIsEncrypted(path) {
		if err := cfg.ValidateAppSelection(); err != nil {
			return nil, err
		}
		if cfg.AppRoutingDisabled {
			return nil, nil
		}
		return splitPathsFromApps(cfg.ActiveApps())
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
	var paths []splitPath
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
		paths = append(paths, splitPath{path, image})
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

func splitPathsFromApps(apps []string) ([]splitPath, error) {
	paths := make([]splitPath, 0, len(apps))
	for _, path := range apps {
		image, err := splitImagePath(path)
		if err != nil {
			return nil, fmt.Errorf("read executable path %q: %w", path, err)
		}
		paths = append(paths, splitPath{path, image})
	}
	return paths, nil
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

func openAppSplit(paths []splitPath, config *conf.Config, installed, vpnOnly bool) (*appSplit, error) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return nil, errors.New("application exclusions require a 64-bit client")
	}
	d := &appSplit{vpnOnly: vpnOnly}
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
		if err := ivpnSplitDriverRunning(); err != nil {
			return nil, err
		}
		session, err := ivpnsplit.Open()
		if err != nil {
			return nil, err
		}
		if err := session.Apply(ivpnsplit.StartupConfig(config.ActiveApps())); err != nil {
			session.Close()
			return nil, err
		}
		d.ivpn = session
		if err := d.blockIVPN(); err != nil {
			return nil, errors.Join(err, d.close())
		}
		return d, nil
	}
	images := make([][]uint16, len(paths))
	for i, p := range paths {
		images[i] = p.image
		d.excluded = append(d.excluded, p.path)
	}
	d.rules = splitConfigBlob(images)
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
	sublayers, err := binary.Append(nil, binary.LittleEndian, firewall.SplitTunnelSublayers())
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
		err := errors.Join(d.blockIVPN(), d.ivpn.Stop())
		d.ivpn.Close()
		d.ivpn = nil
		return err
	}
	return errors.Join(d.suspend(), d.command(splitReset, nil), windows.CloseHandle(d.handle))
}

func (d *appSplit) suspend() error {
	d.clearExcludedUDP()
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
	if d.vpnOnly {
		return d.refreshIVPN(luid)
	}
	if len(d.excluded) == 0 {
		return nil
	}
	ipConfig, uplink, uplink6, err := d.ipConfiguration(luid)
	if err != nil {
		return err
	}
	return d.refreshExclusions(ipConfig, uplink, uplink6, firewall.InstallExcludedUDP)
}

// replaceExclusions updates the running split driver in place. The old
// configuration is restored if the driver or address refresh fails.
func (d *appSplit) replaceExclusions(paths []splitPath, luid winipcfg.LUID) (error, error) {
	oldRules := d.rules
	oldExcluded := slices.Clone(d.excluded)
	oldActive := d.active
	oldLast := d.last
	if len(paths) == 0 {
		if len(oldExcluded) == 0 {
			d.rules = nil
			d.active = false
			d.last = [40]byte{}
			d.clearExcludedUDP()
			return nil, nil
		}
		if err := d.command(splitClear, nil); err != nil {
			return err, nil
		}
		d.rules = nil
		d.excluded = nil
		d.active = false
		d.last = [40]byte{}
		d.clearExcludedUDP()
		return nil, nil
	}
	images := make([][]uint16, len(paths))
	excluded := make([]string, len(paths))
	for i, path := range paths {
		images[i] = path.image
		excluded[i] = path.path
	}
	newRules := splitConfigBlob(images)
	if err := d.command(splitSetConfiguration, newRules); err != nil {
		return err, nil
	}
	d.rules = newRules
	d.excluded = excluded
	d.clearExcludedUDP()
	if err := d.refresh(luid); err != nil {
		var rollbackErr error
		if len(oldExcluded) == 0 {
			rollbackErr = d.command(splitClear, nil)
		} else {
			rollbackErr = d.command(splitSetConfiguration, oldRules)
		}
		d.rules = oldRules
		d.excluded = oldExcluded
		d.active = oldActive
		d.last = oldLast
		d.clearExcludedUDP()
		return err, rollbackErr
	}
	return nil, nil
}

func (d *appSplit) refreshExclusions(ipConfig [40]byte, uplink, uplink6 winipcfg.LUID, install func([]string, uint64, uint64) (*firewall.AppVPNRules, error)) error {
	if d.udpUplink != uplink || d.udpUplink6 != uplink6 {
		d.clearExcludedUDP()
	}
	if err := d.applyAddresses(ipConfig); err != nil {
		return err
	}
	// A replacement adapter can have the same address as the previous one.
	if uplink != 0 && d.udpRules == nil && d.udpRetry.Ready(time.Now()) {
		d.udpUplink = uplink
		d.udpUplink6 = uplink6
		rules, err := install(d.excluded, uint64(uplink), uint64(uplink6))
		d.udpRetry.Record(time.Now(), err, "Excluded app")
		if err == nil {
			d.udpRules = rules
		}
	}
	if d.udpRules != nil {
		d.udpRules.RefreshIPv6()
	}
	return nil
}

func (d *appSplit) clearExcludedUDP() {
	d.udpRules.Close()
	d.udpRules = nil
	d.udpUplink = 0
	d.udpUplink6 = 0
	d.udpRetry = firewall.UDPPolicyRetry{}
}

func (d *appSplit) applyAddresses(addresses [40]byte) error {
	if d.active && d.last == addresses {
		return nil
	}
	if err := d.command(splitRegisterIPs, addresses[:]); err != nil {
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

func (d *appSplit) ipConfiguration(luid winipcfg.LUID) ([40]byte, winipcfg.LUID, winipcfg.LUID, error) {
	var out [40]byte
	var uplink4, uplink6 winipcfg.LUID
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
			return out, 0, 0, err
		}
		if f.family == windows.AF_INET {
			uplink4 = uplink
		} else {
			uplink6 = uplink
		}
		rows, err := winipcfg.GetUnicastIPAddressTable(f.family)
		if err != nil {
			return out, 0, 0, err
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
			return out, 0, 0, errSplitAddressesUnavailable
		}
		if f.family == windows.AF_INET6 && !foundUplink {
			uplink6 = 0
		}
	}
	return out, uplink4, uplink6, nil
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
	// The official IVPN client uses the same exclusive control device.
	other, err := m.OpenService("ivpn-split-tunnel")
	if err == nil {
		state, queryErr := other.Query()
		other.Close()
		if queryErr != nil {
			return queryErr
		}
		if state.State != svc.Stopped {
			return errors.New("the IVPN client is using the application routing driver")
		}
	} else if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return fmt.Errorf("check whether the IVPN client owns the application routing driver: %w", err)
	}
	access := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_START)
	name := windows.StringToUTF16Ptr(ivpnSplitService)
	h, err := windows.OpenService(m.Handle, name, access)
	if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		// A previous uninstall has not finished yet; give it a moment.
		for range 5 {
			time.Sleep(time.Second)
			h, err = windows.OpenService(m.Handle, name, access)
			if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
				break
			}
		}
	}
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		sys, e := windows.GetSystemDirectory()
		if e != nil {
			return e
		}
		if _, e = os.Stat(filepath.Join(sys, "drivers", ivpnsplit.DriverImage)); e != nil {
			return fmt.Errorf("locate the installed application routing driver: %w", e)
		}
		image := windows.StringToUTF16Ptr(`\SystemRoot\System32\drivers\` + ivpnsplit.DriverImage)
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
	state, err := d.ivpn.State()
	if err != nil {
		return err
	}
	if !state.Monitor || !state.Splitting {
		return errors.New("the application routing driver stopped filtering")
	}
	addresses, _, _, err := d.ipConfiguration(luid)
	if err != nil {
		if errors.Is(err, errSplitAddressesUnavailable) {
			// The caller retries this until the tunnel addresses settle.
			// Meanwhile the selected applications must not fall back to the
			// plain uplink; a failure to block them is fatal.
			if blockErr := d.blockIVPN(); blockErr != nil {
				return blockErr
			}
			return errors.Join(errAppVPNAddressesUnavailable, err)
		}
		return errors.Join(err, d.blockIVPN())
	}
	if state.ConfigOK && !d.ivpnBlocked && d.last == addresses {
		return nil
	}
	// Both slots must be set for IPv6 redirection, even if the physical
	// uplink only has IPv4 and the tunnel itself carries IPv6.
	uplink6 := net.IP(addresses[24:40])
	tunnel6 := net.IP(addresses[8:24])
	if uplink6.IsUnspecified() && !tunnel6.IsUnspecified() {
		uplink6 = tunnel6
	}
	cfg := ivpnsplit.Config{
		Mode:       ivpnsplit.ModeVPNOnly,
		TunnelIPv4: net.IP(addresses[0:4]),
		PublicIPv4: net.IP(addresses[4:8]),
		TunnelIPv6: tunnel6,
		PublicIPv6: uplink6,
	}
	if err := d.ivpn.UpdateAddresses(cfg); err != nil {
		return errors.Join(err, d.blockIVPN())
	}
	d.last = addresses
	d.ivpnBlocked = false
	return nil
}

func (d *appSplit) blockIVPN() error {
	if d.ivpnBlocked {
		return nil
	}
	if err := d.ivpn.Block(); err != nil {
		return fmt.Errorf("block application traffic while the tunnel is unavailable: %w", err)
	}
	d.ivpnBlocked = true
	return nil
}
