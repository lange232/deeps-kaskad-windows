package appscan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanFiltersAndDeduplicates(t *testing.T) {
	root := t.TempDir()
	write := func(parts ...string) {
		path := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Vendor", "App", "app.exe")
	write("Other", "app.exe")
	write("Vendor", "App", "unins000.exe")
	write("Vendor", "App", "readme.txt")
	write("Windows", "system32.exe")

	apps := Scan([]string{root})
	if len(apps) != 1 || apps[0].Name != "app" {
		t.Fatalf("scan = %+v", apps)
	}
	if filepath.Base(apps[0].Path) != "app.exe" || !filepath.HasPrefix(apps[0].Path, root) {
		t.Fatalf("unexpected path: %s", apps[0].Path)
	}
}
