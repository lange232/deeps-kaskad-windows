//go:build windows

package appscan

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Start menu shortcuts are the same catalogue the native picker uses: they
// carry the names people see in Windows and do not expose helper binaries
// that live next to an application in Program Files.

var (
	shellLinkCLSID   = windows.GUID{Data1: 0x00021401, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkIID     = windows.GUID{Data1: 0x000214f9, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	persistFileIID   = windows.GUID{Data1: 0x0000010b, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	sFalse                  = 1
	rpcEChangedMode         = 0x80010106
)

// StartMenu returns the executables behind the user's and the shared Start
// Menu shortcuts, deduplicated by target and sorted by the shortcut name.
func StartMenu() []App {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, coinitApartmentThreaded)
	switch hresult(err) {
	case 0, sFalse:
		defer windows.CoUninitialize()
	case rpcEChangedMode:
		// Another component already initialized COM on this thread. Shell
		// link objects are still usable, and we must not uninitialize it.
	default:
		return nil
	}

	var (
		apps []App
		seen = make(map[string]bool)
	)
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_CommonPrograms} {
		root, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry == nil || entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil
			}
			target := shortcutExecutable(path)
			if target == "" {
				return nil
			}
			key := strings.ToLower(filepath.Clean(target))
			if seen[key] {
				return nil
			}
			seen[key] = true
			apps = append(apps, App{
				Name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())),
				Path: filepath.Clean(target),
			})
			return nil
		})
	}
	slices.SortStableFunc(apps, func(a, b App) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path))
	})
	return apps
}

func hresult(err error) uint32 {
	errno, ok := err.(syscall.Errno)
	if !ok {
		if err == nil {
			return 0
		}
		return 1
	}
	return uint32(errno)
}

// comMethod calls a vtable method of an interface created on this COM thread.
func comMethod(object unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	table := *(*unsafe.Pointer)(object)
	method := *(*uintptr)(unsafe.Add(table, index*unsafe.Sizeof(uintptr(0))))
	result, _, _ := syscall.SyscallN(method, append([]uintptr{uintptr(object)}, args...)...)
	return result
}

func shortcutExecutable(path string) string {
	var link unsafe.Pointer
	hr, _, _ := coCreateInstance.Call(
		uintptr(unsafe.Pointer(&shellLinkCLSID)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&shellLinkIID)), uintptr(unsafe.Pointer(&link)))
	if int32(uint32(hr)) < 0 || link == nil {
		return ""
	}
	defer comMethod(link, 2)

	var persist unsafe.Pointer
	if int32(uint32(comMethod(link, 0, uintptr(unsafe.Pointer(&persistFileIID)), uintptr(unsafe.Pointer(&persist))))) < 0 || persist == nil {
		return ""
	}
	defer comMethod(persist, 2)

	name, err := windows.UTF16PtrFromString(path)
	if err != nil || int32(uint32(comMethod(persist, 5, uintptr(unsafe.Pointer(name)), 0))) < 0 {
		return ""
	}
	buf := make([]uint16, 32768)
	if int32(uint32(comMethod(link, 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0))) < 0 {
		return ""
	}
	target := windows.UTF16ToString(buf)
	if expanded, err := windows.UTF16PtrFromString(target); err == nil {
		out := make([]uint16, 32768)
		if n, err := windows.ExpandEnvironmentStrings(expanded, &out[0], uint32(len(out))); err == nil && n > 0 && n <= uint32(len(out)) {
			target = windows.UTF16ToString(out)
		}
	}
	if !validExecutable(target) {
		return ""
	}
	return target
}

func validExecutable(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return false
	}
	if !strings.EqualFold(filepath.Ext(path), ".exe") || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
