// Package appvpndriver configures Windows for the bundled test-signed App VPN driver.
package appvpndriver

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	SetupArg = "/setupappvpntestdriver"

	ExitFailed   = 1
	ExitRestart  = 2
	stateKey     = `SOFTWARE\DEEPS KASKAD\App VPN`
	restartValue = "TestSigningRequestedBoot"
)

var (
	//go:embed DEEPSKASKADAppVPNTest.cer
	certificate []byte

	ErrSecureBoot = errors.New("Secure Boot blocks test signing")
	certStores    = [...]string{"Root", "TrustedPublisher"}
)

type Status struct {
	CertificateInstalled bool
	CertificateKnown     bool
	TestMode             bool
	TestModeKnown        bool
	RestartRequired      bool
	SecureBoot           bool
}

func ReadStatus() Status {
	var status Status
	status.TestMode, status.TestModeKnown = testMode()
	status.SecureBoot = secureBoot()
	status.RestartRequired = status.TestModeKnown && !status.TestMode && restartPending()
	cert, err := certificateContext()
	if err != nil {
		return status
	}
	defer windows.CertFreeCertificateContext(cert)
	installed := true
	for _, name := range certStores {
		found, err := storeHasCertificate(name, cert)
		if err != nil {
			return status
		}
		installed = installed && found
	}
	status.CertificateInstalled = installed
	status.CertificateKnown = true
	return status
}

func testMode() (enabled, known bool) {
	info := struct {
		Length, Options uint32
	}{Length: 8}
	err := windows.NtQuerySystemInformation(windows.SystemCodeIntegrityInformation, unsafe.Pointer(&info), info.Length, nil)
	const codeIntegrityTestSign = 0x02
	return info.Options&codeIntegrityTestSign != 0, err == nil
}

func secureBoot() bool {
	info := [2]byte{} // SecureBootEnabled, SecureBootCapable
	err := windows.NtQuerySystemInformation(windows.SystemSecureBootInformation, unsafe.Pointer(&info), uint32(len(info)), nil)
	if err == nil {
		return info[0] != 0
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\SecureBoot\State`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("UEFISecureBootEnabled")
	return err == nil && value == 1
}

func currentBootTime() (uint64, error) {
	// SYSTEM_TIMEOFDAY_INFORMATION begins with BootTime (a 64-bit FILETIME).
	info := [6]uint64{}
	err := windows.NtQuerySystemInformation(windows.SystemTimeOfDayInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil)
	return info[0], err
}

func restartPending() bool {
	bootTime, err := currentBootTime()
	if err != nil {
		return false
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, stateKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	requestedBoot, _, err := key.GetIntegerValue(restartValue)
	return err == nil && requestedBoot == bootTime
}

func rememberRestart() {
	bootTime, err := currentBootTime()
	if err != nil {
		return
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, stateKey, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		// The live caller also receives the restart requirement via the exit code.
		_ = key.SetQWordValue(restartValue, bootTime)
	}
}

func certificateContext() (*windows.CertContext, error) {
	const expected = "3eb9b18fc791126823c684bc7201d53c59c6722e59cd499d256f5d8c65e3368e"
	if fmt.Sprintf("%x", sha256.Sum256(certificate)) != expected {
		return nil, windows.ERROR_INVALID_DATA
	}
	return windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING, &certificate[0], uint32(len(certificate)))
}

func openStore(name string, flags uint32) (windows.Handle, error) {
	storeName := windows.StringToUTF16Ptr(name)
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_W, 0, 0,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE|flags, uintptr(unsafe.Pointer(storeName)))
	runtime.KeepAlive(storeName)
	return store, err
}

func findCertificate(store windows.Handle, cert *windows.CertContext) (bool, error) {
	found, err := windows.CertFindCertificateInStore(store, windows.X509_ASN_ENCODING, 0,
		windows.CERT_FIND_EXISTING, unsafe.Pointer(cert), nil)
	if errors.Is(err, syscall.Errno(windows.CRYPT_E_NOT_FOUND)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CertFreeCertificateContext(found)
	return bytes.Equal(unsafe.Slice(found.EncodedCert, found.Length), certificate), nil
}

func storeHasCertificate(name string, cert *windows.CertContext) (bool, error) {
	store, err := openStore(name, windows.CERT_STORE_READONLY_FLAG|windows.CERT_STORE_OPEN_EXISTING_FLAG)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.Errno(windows.CRYPT_E_NOT_FOUND)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CertCloseStore(store, 0)
	return findCertificate(store, cert)
}

// Configure installs only the embedded certificate and enables TESTSIGNING
// for the current boot entry. A failure before commit removes only certificates
// inserted by this invocation.
func Configure() (restart bool, err error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return false, windows.ERROR_ELEVATION_REQUIRED
	}
	// A Win32 mutex must be released by the thread that acquired it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Global\DEEPSKASKADAppVPNTestSetup`))
	if mutex == 0 {
		return false, err
	}
	defer windows.CloseHandle(mutex)
	event, err := windows.WaitForSingleObject(mutex, 30000)
	if err != nil {
		return false, err
	}
	if event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		return false, windows.ERROR_BUSY
	}
	defer windows.ReleaseMutex(mutex)

	active, known := testMode()
	if !active && secureBoot() {
		return false, ErrSecureBoot
	}
	x509Cert, err := x509.ParseCertificate(certificate)
	if err != nil {
		return false, err
	}
	if now := time.Now(); now.Before(x509Cert.NotBefore) || now.After(x509Cert.NotAfter) {
		return false, windows.ERROR_TIME_SKEW
	}
	cert, err := certificateContext()
	if err != nil {
		return false, err
	}
	defer windows.CertFreeCertificateContext(cert)
	for _, name := range certStores {
		store, openErr := openStore(name, 0)
		if openErr != nil {
			return false, fmt.Errorf("%s: %w", name, openErr)
		}
		defer windows.CertCloseStore(store, 0)
		found, findErr := findCertificate(store, cert)
		if findErr != nil {
			return false, fmt.Errorf("%s: %w", name, findErr)
		}
		if found {
			continue
		}
		var added *windows.CertContext
		if addErr := windows.CertAddCertificateContextToStore(store, cert, windows.CERT_STORE_ADD_NEW, &added); addErr != nil {
			return false, fmt.Errorf("%s: %w", name, addErr)
		}
		defer func() {
			if err == nil {
				windows.CertFreeCertificateContext(added)
			} else if deleteErr := windows.CertDeleteCertificateFromStore(added); deleteErr != nil {
				err = errors.Join(err, fmt.Errorf("%s (rollback): %w", name, deleteErr))
			}
		}()
	}
	if known && active {
		return false, nil
	}
	if err := enableTestSigning(); err != nil {
		return false, err
	}
	rememberRestart()
	return true, nil
}

func enableTestSigning() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "bcdedit.exe"), "/set", "{current}", "testsigning", "on")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if secureBoot() {
		return ErrSecureBoot
	}
	// BCDEdit writes diagnostic text in the system OEM code page.
	if len(output) > 0 {
		text := make([]uint16, len(output))
		const cpOEM = 1
		if n, decodeErr := windows.MultiByteToWideChar(cpOEM, 0, &output[0], int32(len(output)), &text[0], int32(len(text))); decodeErr == nil {
			return fmt.Errorf("BCDEdit: %w\n%s", err, strings.TrimSpace(windows.UTF16ToString(text[:n])))
		}
	}
	return fmt.Errorf("BCDEdit: %w", err)
}

// StartSetup invokes the fixed setup action through Windows' normal UAC verb.
// The caller owns the returned process handle.
func StartSetup(owner windows.HWND, language string) (windows.Handle, error) {
	path, err := os.Executable()
	if err != nil {
		return 0, err
	}
	type shellExecuteInfo struct {
		Size, Mask                  uint32
		Window                      windows.HWND
		Verb, File, Parameters, Dir *uint16
		Show                        int32
		Instance, IDList            uintptr
		Class                       *uint16
		ClassKey                    windows.Handle
		HotKey                      uint32
		IconOrMonitor, Process      windows.Handle
	}
	const seeMaskNoCloseProcess = 0x40
	const seeMaskNoAsync = 0x100
	const seeMaskFlagNoUI = 0x400
	info := shellExecuteInfo{
		Mask: seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI, Window: owner,
		Verb: windows.StringToUTF16Ptr("runas"), File: windows.StringToUTF16Ptr(path),
		Parameters: windows.StringToUTF16Ptr(SetupArg + " " + language),
		Show:       windows.SW_HIDE,
	}
	info.Size = uint32(unsafe.Sizeof(info))
	call := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	result, _, err := call.Call(uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return 0, err
	}
	if info.Process == 0 {
		return 0, windows.ERROR_INVALID_HANDLE
	}
	return info.Process, nil
}
