// Package appscan finds installed executables for the in-window application
// picker. The scan is deliberately shallow and forgiving: it is a convenience
// list, not an inventory of every file on disk.
package appscan

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// App is one executable offered to the user.
type App struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

const (
	// maxDepth keeps the walk out of deeply nested SDK and game directories.
	maxDepth = 4
	// limit caps the list so the dialog stays responsive.
	limit = 400
)

var skipDirs = map[string]bool{
	"winsxs":                    true,
	"installer":                 true,
	"windowsapps":               true,
	"windows defender":          true,
	"windows mail":              true,
	"windows nt":                true,
	"driverstore":               true,
	"$recycle.bin":              true,
	"system volume information": true,
	"windows":                   true,
	"microsoft":                 true,
	"common files":              true,
	"packages":                  true,
}

var noisyPrefixes = []string{
	"unins", "setup", "update", "install", "vc_redist", "vcredist", "dotnet",
	"directx", "dxsetup", "crashpad", "crashreporter", "elevate", "helper",
}

// Scan walks the given roots and returns executables deduplicated by file
// name. Errors are ignored: unreadable directories simply do not contribute.
func Scan(roots []string) []App {
	seen := make(map[string]bool)
	var apps []App
	for _, root := range roots {
		walk(filepath.Clean(root), 0, seen, &apps)
	}
	sort.Slice(apps, func(i, j int) bool {
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	return apps
}

// ScanFolder lists the executables below one chosen folder. Unlike Scan it
// keeps executables with the same base name in different subfolders, because
// they are different programs.
func ScanFolder(root string) []App {
	seen := make(map[string]bool)
	var apps []App
	walkFolder(filepath.Clean(root), 0, seen, &apps)
	sort.SliceStable(apps, func(i, j int) bool {
		if n := strings.Compare(strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)); n != 0 {
			return n < 0
		}
		return strings.ToLower(apps[i].Path) < strings.ToLower(apps[j].Path)
	})
	return apps
}

func walkFolder(dir string, depth int, seen map[string]bool, apps *[]App) {
	if depth > maxDepth || len(*apps) >= limit {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			if skipDirs[strings.ToLower(name)] || strings.HasPrefix(name, ".") {
				continue
			}
			walkFolder(filepath.Join(dir, name), depth+1, seen, apps)
			continue
		}
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".exe") || noisyBinary(lower) {
			continue
		}
		path := filepath.Join(dir, name)
		key := strings.ToLower(path)
		if seen[key] {
			continue
		}
		seen[key] = true
		*apps = append(*apps, App{
			Name: strings.TrimSuffix(name, filepath.Ext(name)),
			Path: path,
		})
		if len(*apps) >= limit {
			return
		}
	}
}

func walk(dir string, depth int, seen map[string]bool, apps *[]App) {
	if depth > maxDepth || len(*apps) >= limit {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			if skipDirs[strings.ToLower(name)] || strings.HasPrefix(name, ".") {
				continue
			}
			walk(filepath.Join(dir, name), depth+1, seen, apps)
			continue
		}
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".exe") || noisyBinary(lower) {
			continue
		}
		base := strings.TrimSuffix(lower, ".exe")
		if seen[base] {
			continue
		}
		seen[base] = true
		*apps = append(*apps, App{
			Name: strings.TrimSuffix(name, filepath.Ext(name)),
			Path: filepath.Join(dir, name),
		})
		if len(*apps) >= limit {
			return
		}
	}
}

func noisyBinary(lower string) bool {
	for _, prefix := range noisyPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
