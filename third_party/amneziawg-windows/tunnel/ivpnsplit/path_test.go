package ivpnsplit

import (
	"strings"
	"testing"
)

func TestNormalizeImagePath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"dos", `C:\Windows\notepad.exe`, `\??\C:\Windows\notepad.exe`},
		{"lower drive", `c:\windows\notepad.exe`, `\??\C:\windows\notepad.exe`},
		{"forward slashes", `C:/Windows/notepad.exe`, `\??\C:\Windows\notepad.exe`},
		{"already native", `\??\C:\Windows\notepad.exe`, `\??\C:\Windows\notepad.exe`},
		{"win32 prefix", `\\?\C:\Program Files\App.exe`, `\??\C:\Program Files\App.exe`},
		{"unc", `\\server\share\app.exe`, `\??\UNC\server\share\app.exe`},
		{"win32 unc", `\\?\UNC\server\share\app.exe`, `\??\UNC\server\share\app.exe`},
		{"native unc", `\??\UNC\server\share\app.exe`, `\??\UNC\server\share\app.exe`},
		{"dot components", `C:\Windows\.\System32\..\notepad.exe`, `\??\C:\Windows\notepad.exe`},
		{"double separators", `C:\Windows\\notepad.exe`, `\??\C:\Windows\notepad.exe`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeImagePath(tt.in)
			if err != nil {
				t.Fatalf("normalizeImagePath(%q): %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("normalizeImagePath(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizeImagePathRejectsRelative(t *testing.T) {
	tests := []string{
		"",
		"notepad.exe",
		`.\notepad.exe`,
		`..\notepad.exe`,
		`C:notepad.exe`,
		`\Windows\notepad.exe`,
		`C:\`,
		`C:\Windows\..\..\notepad.exe`,
		`\\server\share`,
		"native\x00path",
	}
	for _, path := range tests {
		if _, err := normalizeImagePath(path); err == nil {
			t.Errorf("normalizeImagePath(%q) accepted a relative or invalid path", path)
		}
	}
}

func TestNormalizeImagePathsDeduplicates(t *testing.T) {
	got, err := normalizeImagePaths([]string{
		`C:\Apps\Tool.exe`,
		`c:\apps\tool.EXE`,
		`\??\C:/Apps/Tool.exe`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d paths, want 1: %q", len(got), got)
	}
	if got[0] != `\??\C:\Apps\Tool.exe` {
		t.Fatalf("unexpected normalized path %q", got[0])
	}
}

func TestNormalizeImagePathsReportsBadPath(t *testing.T) {
	_, err := normalizeImagePaths([]string{`C:\a.exe`, `relative.exe`})
	if err == nil {
		t.Fatal("relative path was accepted")
	}
	if !strings.Contains(err.Error(), `relative.exe`) {
		t.Fatalf("error does not name the bad path: %v", err)
	}
}
