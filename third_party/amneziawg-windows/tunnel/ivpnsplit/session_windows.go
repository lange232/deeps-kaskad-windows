//go:build windows

package ivpnsplit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

var errSessionClosed = errors.New("session is closed")

const DriverImage = "ivpn-split-tunnel.sys"

// DriverInstalled checks for the image installed by MSI. The kernel service
// is created only on first use, so it need not exist yet.
func DriverInstalled() bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "drivers", DriverImage))
	return err == nil && info.Mode().IsRegular()
}

// IOCTLError reports a failed driver command. Code is the value passed to
// DeviceIoControl, exactly as the driver expects it (without CTL_CODE).
type IOCTLError struct {
	Operation string
	Code      uint32
	Err       error
}

func (e *IOCTLError) Error() string {
	return fmt.Sprintf("IVPN split tunnel: %s (IOCTL 0x%X) failed: %s", e.Operation, e.Code, describeWinError(e.Err))
}

func (e *IOCTLError) Unwrap() error {
	return e.Err
}

func describeWinError(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("%v (Windows error %d)", errno, uint32(errno))
	}
	return err.Error()
}

// Session is an open handle to the IVPN split-tunnel control device.
type Session struct {
	handle windows.Handle
}

// Open opens \\.\IVPNSPLITTUNNEL for reading and writing.
func Open() (*Session, error) {
	if runtime.GOARCH != "amd64" {
		return nil, errors.New("the IVPN split-tunnel driver requires windows/amd64")
	}
	name, err := windows.UTF16PtrFromString(devicePath)
	if err != nil {
		return nil, fmt.Errorf("encode device path: %w", err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %s", devicePath, describeWinError(err))
	}
	return &Session{handle: handle}, nil
}

// Apply replaces the running configuration with cfg. It stops any existing
// split, sets addresses and images, starts the process monitor, seeds the
// already running matching processes and starts splitting.
//
// If a step fails, Apply makes a best effort to stop the driver and returns
// both errors.
func (s *Session) Apply(cfg Config) error {
	images, err := normalizeImagePaths(cfg.Images)
	if err != nil {
		return err
	}
	addresses, err := cfg.encodeAddresses()
	if err != nil {
		return err
	}
	blob, err := encodeImageBlob(images)
	if err != nil {
		return err
	}

	if err := s.stopAll(); err != nil {
		return err
	}

	steps := []struct {
		operation string
		code      uint32
		input     []byte
	}{
		{"set addresses", ioctlSetAddresses, addresses[:]},
		{"set images", ioctlSetImages, blob},
		{"start process monitor", ioctlProcMonitor, nil},
	}
	for _, step := range steps {
		if err := s.command(step.operation, step.code, step.input); err != nil {
			return errors.Join(err, s.stopAll())
		}
	}

	if err := s.seedProcesses(images); err != nil {
		return errors.Join(err, s.stopAll())
	}

	if err := s.command("start split tunnel", ioctlStartSplit, nil); err != nil {
		return errors.Join(err, s.stopAll())
	}
	return nil
}

// UpdateAddresses changes the redirect targets without removing filters or
// restarting the process monitor.
func (s *Session) UpdateAddresses(cfg Config) error {
	addresses, err := cfg.encodeAddresses()
	if err != nil {
		return err
	}
	return s.command("update addresses", ioctlSetAddresses, addresses[:])
}

// Block keeps the filters and process monitor active but clears their redirect
// targets. IVPN's authorization callouts block tracked processes when their
// address family has no redirect target.
func (s *Session) Block() error {
	var addresses [addressConfigSize]byte
	return s.command("block selected processes", ioctlSetAddresses, addresses[:])
}

// State returns the current driver state.
func (s *Session) State() (State, error) {
	var out [stateSize]byte
	n, err := s.ioctl("get state", ioctlGetState, nil, out[:])
	if err != nil {
		return State{}, err
	}
	if n != stateSize {
		return State{}, fmt.Errorf("IVPN split tunnel: get state returned %d bytes, want %d", n, stateSize)
	}
	return stateFromBytes(out[:])
}

// Stop stops splitting and removes the driver configuration. It is safe to
// call when no split is running.
func (s *Session) Stop() error {
	return s.stopAll()
}

// Close closes the device handle. It does not stop a running split; call Stop
// first when that is wanted.
func (s *Session) Close() {
	if s == nil {
		return
	}
	if s.handle != 0 && s.handle != windows.InvalidHandle {
		windows.CloseHandle(s.handle)
	}
	s.handle = windows.InvalidHandle
}

func (s *Session) stopAll() error {
	return s.command("stop all", ioctlStopAll, nil)
}

func (s *Session) command(operation string, code uint32, input []byte) error {
	_, err := s.ioctl(operation, code, input, nil)
	return err
}

func (s *Session) ioctl(operation string, code uint32, input, output []byte) (uint32, error) {
	if s == nil || s.handle == 0 || s.handle == windows.InvalidHandle {
		return 0, &IOCTLError{Operation: operation, Code: code, Err: errSessionClosed}
	}
	var returned uint32
	err := windows.DeviceIoControl(s.handle, code,
		bytePointer(input), uint32(len(input)),
		bytePointer(output), uint32(len(output)),
		&returned, nil)
	if err != nil {
		return 0, &IOCTLError{Operation: operation, Code: code, Err: err}
	}
	return returned, nil
}

func bytePointer(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}
