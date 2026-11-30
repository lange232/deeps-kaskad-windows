package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lxn/win"
)

func TestMergeAppCandidates(t *testing.T) {
	items := []appCandidate{
		{name: "Browser", path: `C:\Apps\browser.exe`, startMenu: true},
		{path: `c:\apps\BROWSER.EXE`, running: true},
		{name: "Editor", path: `C:\Apps\editor.exe`, startMenu: true},
		{name: "Ignored", path: `\\server\share\remote.exe`, startMenu: true},
		{name: "Duplicate", path: `C:\Apps\saved.exe`, running: true},
		{name: "Not executable", path: `C:\Apps\test.lnk`, startMenu: true},
	}
	got := mergeAppCandidates(items, []string{`c:\apps\SAVED.exe`})
	if len(got) != 2 {
		t.Fatalf("expected two unique candidates, got %+v", got)
	}
	if got[0].name != "Browser" || !got[0].running || !got[0].startMenu {
		t.Fatalf("sources not merged or running application not first: %+v", got[0])
	}
	if got[1].name != "Editor" {
		t.Fatalf("unexpected second application: %+v", got[1])
	}
}

func TestShortcutExecutable(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "Example.lnk")
	target, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:TEST_LINK); $s.TargetPath = $env:TEST_TARGET; $s.Save()`)
	cmd.Env = append(os.Environ(), "TEST_LINK="+link, "TEST_TARGET="+target)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create test shortcut: %v: %s", err, output)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result := win.CoInitializeEx(nil, 2)
	if int32(result) < 0 {
		t.Fatalf("initialize COM: %#x", uint32(result))
	}
	defer win.CoUninitialize()
	got := shortcutExecutable(link)
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(target)) {
		t.Fatalf("shortcut returned %q, want %q", got, target)
	}
}
