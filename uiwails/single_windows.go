//go:build windows

package uiwails

import (
	"errors"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"deepskaskad/windows/version"
	"golang.org/x/sys/windows"
)

// The UI process keeps a named mutex for its lifetime and creates a hidden
// top-level window with a well-known class. A later launch finds the window by
// class and posts a registered message; the running process then raises its
// real window.
const (
	instanceMutexName = `Local\DEEPS KASKAD Wails UI`
	raiseWindowClass  = "DEEPS KASKAD Wails"
	raiseWindowTitle  = "DEEPS KASKAD Wails"
	raiseMessageName  = "DEEPS KASKAD Wails Activate"

	wmApp     = 0x8000
	wmClose   = 0x0010
	wmDestroy = 0x0002
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandle       = kernel32.NewProc("GetModuleHandleW")
	user32                    = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassEx       = user32.NewProc("RegisterClassExW")
	procCreateWindowEx        = user32.NewProc("CreateWindowExW")
	procDefWindowProc         = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procDispatchMessage       = user32.NewProc("DispatchMessageW")
	procFindWindow            = user32.NewProc("FindWindowW")
	procGetMessage            = user32.NewProc("GetMessageW")
	procPostMessage           = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procRegisterWindowMessage = user32.NewProc("RegisterWindowMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procIsWindowVisible       = user32.NewProc("IsWindowVisible")
)

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type point struct {
	X, Y int32
}

type winMessage struct {
	Hwnd     windows.Handle
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

func utf16Ptr(value string) *uint16 {
	ptr, _ := windows.UTF16PtrFromString(value)
	return ptr
}

// singleInstance owns the per-session mutex that marks the running UI process.
type singleInstance struct {
	handle windows.Handle
}

// acquireInstance creates the instance mutex. already is true when another UI
// process for this session holds it.
func acquireInstance() (instance *singleInstance, already bool, err error) {
	handle, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(instanceMutexName))
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			windows.CloseHandle(handle)
			return nil, true, nil
		}
		return nil, false, err
	}
	return &singleInstance{handle: handle}, false, nil
}

func (instance *singleInstance) release() {
	if instance == nil || instance.handle == 0 {
		return
	}
	windows.CloseHandle(instance.handle)
	instance.handle = 0
}

// instanceExists reports whether a UI process is running, without taking
// ownership of the mutex.
func instanceExists() bool {
	handle, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(instanceMutexName))
	if err != nil {
		return false
	}
	windows.CloseHandle(handle)
	return true
}

// Raise asks an already running UI process to show its window. It returns false
// when no UI process is running, so the caller can continue with a normal
// start.
func Raise() bool {
	if !instanceExists() {
		return false
	}
	return raiseExistingInstance(5 * time.Second)
}

// WaitForWindowThenQuit blocks until a UI process creates its raise window,
// then asks it to show the window and exits. The installer uses it after
// starting the manager service, to bring the new window to the foreground
// instead of leaving an elevated process behind.
func WaitForWindowThenQuit() {
	hwnd, ok := waitForRaiseWindow(time.Now().Add(60 * time.Second))
	if !ok {
		return
	}
	postMessage(hwnd, raiseMessage(), 0, 0)
	os.Exit(0)
}

func raiseExistingInstance(timeout time.Duration) bool {
	// Waits briefly for the other process to finish creating its raise
	// window (it may still be starting) and then posts the raise message.
	hwnd, ok := waitForRaiseWindow(time.Now().Add(timeout))
	if !ok {
		return false
	}
	postMessage(hwnd, raiseMessage(), 0, 0)
	return true
}

func waitForRaiseWindow(deadline time.Time) (windows.Handle, bool) {
	className, title := utf16Ptr(raiseWindowClass), utf16Ptr(raiseWindowTitle)
	defer runtime.KeepAlive(className)
	defer runtime.KeepAlive(title)
	for {
		if hwnd, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title))); hwnd != 0 {
			return windows.Handle(hwnd), true
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func postMessage(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) {
	procPostMessage.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
}

// WaitForMainWindow reports whether the running UI process shows its main
// window. A second launch posts an activation message and exits; when the
// first process is a windowless zombie the message changes nothing, so the
// launcher waits and tells the user instead of exiting silently.
func WaitForMainWindow(timeout time.Duration) bool {
	title := utf16Ptr(version.ProductName)
	defer runtime.KeepAlive(title)
	deadline := time.Now().Add(timeout)
	for {
		if hwnd, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(title))); hwnd != 0 {
			if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// raiseMessage returns a message id that is identical in every process of the
// session, so a launched second copy can post it to the first one.
var raiseMessage = sync.OnceValue(func() uint32 {
	name := utf16Ptr(raiseMessageName)
	defer runtime.KeepAlive(name)
	if id, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(name))); id != 0 {
		return uint32(id)
	}
	return wmApp + 41
})

// raiseHandler is the callback invoked when another process asks for the
// window. It is stored atomically because the message loop reads it from the
// dedicated raise thread.
var raiseHandler atomic.Value

var raiseWndProc = syscall.NewCallback(func(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case raiseMessage():
		if handler, ok := raiseHandler.Load().(func()); ok {
			handler()
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	value, _, _ := procDefWindowProc.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return value
})

// startRaiseServer creates the hidden window on a dedicated locked thread with
// its own message loop. The returned function stops that loop.
func startRaiseServer(handler func(), logger *slog.Logger) func() {
	raiseHandler.Store(handler)
	ready := make(chan windows.Handle, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		className := utf16Ptr(raiseWindowClass)
		title := utf16Ptr(raiseWindowTitle)
		instance, _, _ := procGetModuleHandle.Call(0)
		windowClass := wndClassEx{
			CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
			LpfnWndProc:   raiseWndProc,
			HInstance:     windows.Handle(instance),
			LpszClassName: className,
		}
		// Failure means the class already exists in this process, which is
		// harmless: the existing registration is what CreateWindowEx needs.
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&windowClass)))

		// A hidden top-level window, not a message-only one: FindWindow only
		// enumerates top-level windows, and the second launch has to locate
		// this one by class.
		hwnd, _, _ := procCreateWindowEx.Call(0,
			uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), 0,
			0, 0, 0, 0, 0, 0, uintptr(instance), 0)
		runtime.KeepAlive(className)
		runtime.KeepAlive(title)
		ready <- windows.Handle(hwnd)
		if hwnd == 0 {
			return
		}

		for {
			var msg winMessage
			result, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(result) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()

	hwnd := <-ready
	if hwnd == 0 {
		logger.Warn("cannot create the single-instance activation window")
		return func() {}
	}
	logger.Debug("single-instance activation window created")
	return func() {
		postMessage(hwnd, wmClose, 0, 0)
	}
}
