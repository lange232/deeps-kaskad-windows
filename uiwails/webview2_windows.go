//go:build windows

package uiwails

import (
	"os"
	"path/filepath"

	"deepskaskad/windows/version"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const webView2DownloadURL = "https://developer.microsoft.com/microsoft-edge/webview2/"

// webView2RuntimeInstalled mirrors the WebView2 detection documented by
// Microsoft: the Evergreen runtime registers its version in EdgeUpdate under
// a per-machine or per-user key, and also installs into an Application
// directory next to Edge or in the user profile.
func webView2RuntimeInstalled() bool {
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

// reportMissingWebView2 tells the user what is missing in both interface
// languages and where to get it, then Run returns errWebView2Missing.
func reportMissingWebView2() {
	message := version.ProductName + " cannot start the Wails interface: " +
		"the Microsoft Edge WebView2 Runtime is not installed.\n\n" +
		"Install the Evergreen WebView2 Runtime from\n" + webView2DownloadURL +
		"\nand start " + version.ProductName + " again.\n\n" +
		version.ProductName + " не удалось запустить интерфейс Wails: " +
		"не установлена среда Microsoft Edge WebView2.\n\n" +
		"Установите Evergreen WebView2 Runtime:\n" + webView2DownloadURL +
		"\nи запустите " + version.ProductName + " снова."
	windows.MessageBox(0,
		windows.StringToUTF16Ptr(message),
		windows.StringToUTF16Ptr(version.ProductName),
		windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
