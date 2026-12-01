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

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// The UI process keeps a named mutex for its lifetime and creates a hidden
// message-only window with a well-known class. A later launch finds the window
// by class and posts a registered message; the running process then raises its
// real window. This mirrors the native interface's raise.go, but uses a class
// of its own so both interfaces can coexist during the migration.
const (
	instanceMutexName = `Local\DEEPS KASKAD Wails UI`
	raiseWindowClass  = "DEEPS KASKAD Wails"
	raiseWindowTitle  = "DEEPS KASKAD Wails"
	raiseMessageName  = "DEEPS KASKAD Wails Activate"
)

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
	deadline := time.Now().Add(60 * time.Second)
	hwnd, ok := waitForRaiseWindow(deadline)
	if !ok {
		return
	}
	win.PostMessage(hwnd, raiseMessage(), 0, 0)
	os.Exit(0)
}

// raiseExistingInstance waits briefly for the other process to finish creating
// its raise window (it may still be starting) and then posts the raise message.
func raiseExistingInstance(timeout time.Duration) bool {
	hwnd, ok := waitForRaiseWindow(time.Now().Add(timeout))
	if !ok {
		return false
	}
	win.PostMessage(hwnd, raiseMessage(), 0, 0)
	return true
}

func waitForRaiseWindow(deadline time.Time) (win.HWND, bool) {
	className := windows.StringToUTF16Ptr(raiseWindowClass)
	title := windows.StringToUTF16Ptr(raiseWindowTitle)
	for {
		if hwnd := win.FindWindow(className, title); hwnd != 0 {
			return hwnd, true
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// raiseMessage returns a message id that is identical in every process of the
// session, so a launched second copy can post it to the first one.
var raiseMessage = sync.OnceValue(func() uint32 {
	if id := win.RegisterWindowMessage(windows.StringToUTF16Ptr(raiseMessageName)); id != 0 {
		return id
	}
	return uint32(win.WM_APP) + 41
})

// raiseHandler is the callback invoked when another process asks for the
// window. It is stored atomically because the message loop reads it from the
// dedicated raise thread.
var raiseHandler atomic.Value

var raiseWndProc = syscall.NewCallback(func(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case raiseMessage():
		if handler, ok := raiseHandler.Load().(func()); ok {
			handler()
		}
		return 0
	case win.WM_CLOSE:
		win.DestroyWindow(hwnd)
		return 0
	case win.WM_DESTROY:
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(hwnd, msg, wParam, lParam)
})

// startRaiseServer creates the hidden window on a dedicated locked thread with
// its own message loop. The returned function stops that loop.
func startRaiseServer(handler func(), logger *slog.Logger) func() {
	raiseHandler.Store(handler)
	ready := make(chan win.HWND, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		className := windows.StringToUTF16Ptr(raiseWindowClass)
		instance := win.GetModuleHandle(nil)
		windowClass := win.WNDCLASSEX{
			CbSize:        uint32(unsafe.Sizeof(win.WNDCLASSEX{})),
			LpfnWndProc:   raiseWndProc,
			HInstance:     instance,
			LpszClassName: className,
		}
		// Failure means the class already exists in this process, which is
		// harmless: the existing registration is what CreateWindowEx needs.
		win.RegisterClassEx(&windowClass)

		// A hidden top-level window, not a message-only one: FindWindow only
		// enumerates top-level windows, and the second launch has to locate
		// this one by class.
		hwnd := win.CreateWindowEx(0, className, windows.StringToUTF16Ptr(raiseWindowTitle), 0,
			0, 0, 0, 0, 0, 0, instance, nil)
		ready <- hwnd
		if hwnd == 0 {
			return
		}

		var msg win.MSG
		for {
			result := win.GetMessage(&msg, 0, 0, 0)
			if result == 0 || result == -1 {
				return
			}
			win.TranslateMessage(&msg)
			win.DispatchMessage(&msg)
		}
	}()

	hwnd := <-ready
	if hwnd == 0 {
		logger.Warn("cannot create the single-instance activation window")
		return func() {}
	}
	logger.Debug("single-instance activation window created")
	return func() {
		win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
	}
}
