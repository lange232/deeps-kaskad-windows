// Package appvpndriver removes settings left by the former test-signed driver.
package appvpndriver

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	RollbackArg = "/rollbackappvpntestdriver"

	ExitFailed        = 1
	ExitRestart       = 2
	ExitFailedRestart = 3
	stateKey          = `SOFTWARE\DEEPS KASKAD\App VPN`
	enableBootValue   = "TestSigningRequestedBoot"
	disableBootValue  = "TestSigningDisableRequestedBoot"
)

var (
	//go:embed DEEPSKASKADAppVPNTest.cer
	certificate []byte

	certStores = [...]string{"Root", "TrustedPublisher"}
)

type Status struct {
	CertificateInstalled bool
	CertificatePresent   bool
	CertificateKnown     bool
	TestMode             bool
	TestModeKnown        bool
	EnablePending        bool
	DisablePending       bool
	SecureBoot           bool
}

func ReadStatus() Status {
	var status Status
	status.TestMode, status.TestModeKnown = testMode()
	status.SecureBoot = secureBoot()
	status.EnablePending, status.DisablePending = pendingTestSigning()
	cert, err := certificateContext()
	if err != nil {
		return status
	}
	defer windows.CertFreeCertificateContext(cert)
	installed, known := true, true
	for _, name := range certStores {
		found, err := storeHasCertificate(name, cert)
		if err != nil {
			known = false
		}
		installed = installed && found
		status.CertificatePresent = status.CertificatePresent || found
	}
	status.CertificateInstalled = installed
	status.CertificateKnown = known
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

func pendingTestSigning() (enable, disable bool) {
	bootTime, err := currentBootTime()
	if err != nil {
		return false, false
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, stateKey, registry.QUERY_VALUE)
	if err != nil {
		return false, false
	}
	defer key.Close()
	enableBoot, _, err := key.GetIntegerValue(enableBootValue)
	enable = err == nil && enableBoot == bootTime
	disableBoot, _, err := key.GetIntegerValue(disableBootValue)
	disable = err == nil && disableBoot == bootTime
	return enable, disable
}

func rememberTestSigningRollback(restart bool) {
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, stateKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	_ = key.DeleteValue(enableBootValue)
	if !restart {
		_ = key.DeleteValue(disableBootValue)
		return
	}
	// The live caller also receives the restart requirement via the exit code.
	if bootTime, err := currentBootTime(); err == nil {
		_ = key.SetQWordValue(disableBootValue, bootTime)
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
	// Use the physical machine store so rollback cannot remove entries supplied
	// by Group Policy or another store in the logical collection.
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_REGISTRY_W, 0, 0,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE|flags, uintptr(unsafe.Pointer(storeName)))
	runtime.KeepAlive(storeName)
	return store, err
}

func findCertificate(store windows.Handle, cert *windows.CertContext) (*windows.CertContext, error) {
	found, err := windows.CertFindCertificateInStore(store, windows.X509_ASN_ENCODING, 0,
		windows.CERT_FIND_EXISTING, unsafe.Pointer(cert), nil)
	if errors.Is(err, syscall.Errno(windows.CRYPT_E_NOT_FOUND)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(unsafe.Slice(found.EncodedCert, found.Length), certificate) {
		windows.CertFreeCertificateContext(found)
		return nil, nil
	}
	return found, nil
}

func missingStore(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.Errno(windows.CRYPT_E_NOT_FOUND))
}

func storeHasCertificate(name string, cert *windows.CertContext) (bool, error) {
	store, err := openStore(name, windows.CERT_STORE_READONLY_FLAG|windows.CERT_STORE_OPEN_EXISTING_FLAG)
	if missingStore(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CertCloseStore(store, 0)
	found, err := findCertificate(store, cert)
	if found != nil {
		windows.CertFreeCertificateContext(found)
	}
	return found != nil, err
}

func Rollback() (bool, error) {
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

	status := ReadStatus()
	if !status.CertificatePresent && !status.EnablePending {
		return status.DisablePending && (!status.TestModeKnown || status.TestMode), nil
	}
	cert, err := certificateContext()
	if err != nil {
		return false, err
	}
	defer windows.CertFreeCertificateContext(cert)
	restart := !status.TestModeKnown || status.TestMode
	// Set the next boot explicitly even when test mode is off now: it may
	// have been enabled outside the app since the current boot.
	if !status.DisablePending && (restart || status.EnablePending || !status.SecureBoot) {
		if err := disableTestSigning(); err != nil {
			return false, err
		}
	}
	rememberTestSigningRollback(restart)

	var result error
	for _, name := range certStores {
		if err := removeCertificate(name, cert); err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", name, err))
		}
	}
	return restart, result
}

func removeCertificate(name string, cert *windows.CertContext) error {
	store, err := openStore(name, windows.CERT_STORE_OPEN_EXISTING_FLAG)
	if missingStore(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	found, err := findCertificate(store, cert)
	if found == nil {
		return err
	}
	return windows.CertDeleteCertificateFromStore(found)
}

func disableTestSigning() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "bcdedit.exe"), "/set", "{current}", "testsigning", "off")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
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
