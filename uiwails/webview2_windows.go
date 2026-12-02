//go:build windows

package uiwails

import (
	"os"
	"path/filepath"

	"deepskaskad/windows/version"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	webView2DownloadURL = "https://developer.microsoft.com/microsoft-edge/webview2/"
	webView2NoticeValue = "WebView2FallbackNotice"
	webView2RegistryKey = `Software\DEEPS KASKAD`
)

// WebView2Available reports whether the Evergreen WebView2 Runtime is
// installed. The client falls back to the native interface when it is not.
func WebView2Available() bool {
	return webView2RuntimeInstalled()
}

func webView2RuntimeInstalled() bool {
	// Diagnostic override: lets the fallback path be exercised on a machine
	// that does have the runtime. It is not used by normal installations.
	if os.Getenv("DEEPS_KASKAD_NO_WEBVIEW2") == "1" {
		return false
	}
	if key, err := registry.OpenKey(registry.CURRENT_USER, webView2RegistryKey, registry.QUERY_VALUE); err == nil {
		forced, _, err := key.GetIntegerValue("ForceNoWebView2")
		key.Close()
		if err == nil && forced == 1 {
			return false
		}
	}

	const clientID = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, entry := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + clientID},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + clientID},
		{registry.CURRENT_USER, `Software\Microsoft\EdgeUpdate\Clients\` + clientID},
	} {
		key, err := registry.OpenKey(entry.root, entry.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, _, err := key.GetStringValue("pv")
		key.Close()
		if err == nil && value != "" && value != "0.0.0.0" {
			return true
		}
	}

	for _, base := range []string{
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramFiles"),
		os.Getenv("LOCALAPPDATA"),
	} {
		if base == "" {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(base, "Microsoft", "EdgeWebView", "Application"))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && name != "" && name[0] >= '0' && name[0] <= '9' {
				return true
			}
		}
	}
	return false
}

// NotifyWebView2Fallback explains once per user why the classic interface is
// being used. The value is cleared when Wails starts successfully, so losing
// the runtime again produces a new notice.
func NotifyWebView2Fallback() {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, webView2RegistryKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err == nil {
		shown, _, readErr := key.GetIntegerValue(webView2NoticeValue)
		if readErr == nil && shown == 1 {
			key.Close()
			return
		}
		_ = key.SetDWordValue(webView2NoticeValue, 1)
		key.Close()
	}

	message := version.ProductName + " will use the classic interface because the " +
		"Microsoft Edge WebView2 Runtime is not installed.\n\n" +
		"Install the Evergreen WebView2 Runtime from\n" + webView2DownloadURL +
		"\nto use the Wails interface. The classic interface needs no additional components.\n\n" +
		version.ProductName + " будет использовать классический интерфейс: " +
		"не установлена среда Microsoft Edge WebView2.\n\n" +
		"Установите Evergreen WebView2 Runtime:\n" + webView2DownloadURL +
		"\nчтобы использовать интерфейс Wails. Классическому интерфейсу дополнительные компоненты не нужны."
	windows.MessageBox(0,
		windows.StringToUTF16Ptr(message),
		windows.StringToUTF16Ptr(version.ProductName),
		windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}

// ClearWebView2Notice allows a future missing-runtime fallback to notify again.
func ClearWebView2Notice() {
	key, err := registry.OpenKey(registry.CURRENT_USER, webView2RegistryKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	_ = key.DeleteValue(webView2NoticeValue)
}
