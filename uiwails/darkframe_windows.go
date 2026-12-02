//go:build windows

package uiwails

import (
	"log/slog"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// darkTitleBar asks DWM to draw the non-client area in dark mode. Windows uses
// attribute 20 (19 on 1809-1909) and ignores it on versions that predate the
// feature, which keeps the call harmless everywhere.
func darkTitleBar(window *application.WebviewWindow, logger *slog.Logger) {
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			native := window.NativeWindow()
			if native != nil {
				setDarkTitleBar(uintptr(native), logger)
				return
			}
			if time.Now().After(deadline) {
				logger.Warn("dark title bar skipped: window handle unavailable")
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
}

func setDarkTitleBar(hwnd uintptr, logger *slog.Logger) {
	dwm := windows.NewLazySystemDLL("dwmapi.dll")
	proc := dwm.NewProc("DwmSetWindowAttribute")
	if err := proc.Find(); err != nil {
		logger.Warn("dark title bar unavailable", "error", err)
		return
	}
	enabled := int32(1)
	for _, attribute := range []uintptr{20, 19} {
		status, _, _ := proc.Call(hwnd, attribute, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
		if status == 0 {
			return
		}
	}
	logger.Warn("DWM rejected the dark title bar attribute")
}
