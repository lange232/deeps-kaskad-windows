package tunnelfiles

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func writeZip(t *testing.T, dir, name string, files map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	writer := zip.NewWriter(file)
	for entry, content := range files {
		target, err := writer.Create(entry)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := target.Write([]byte(content)); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
	return path
}

func TestReadConfFile(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "Home Office.conf", "[Interface]\nPrivateKey = a\n")
	configs, err := Read([]string{path})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(configs) != 1 || configs[0].Name != "Home Office" || configs[0].Text != "[Interface]\nPrivateKey = a\n" {
		t.Fatalf("configs = %+v", configs)
	}
}

func TestReadZipWithNestedConfigs(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "tunnels.zip", map[string]string{
		"alpha.conf":            "alpha",
		"nested/beta.conf":      "beta",
		"nested/readme.txt":     "ignored",
		"nested/gamma.CONF":     "gamma",
		"nested/other/notes.md": "ignored",
	})
	configs, err := Read([]string{path})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var names []string
	for _, config := range configs {
		names = append(names, config.Name)
	}
	slices.Sort(names)
	want := []string{"alpha", "beta", "gamma"}
	if !slices.Equal(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
}

func TestReadIgnoresUnknownExtensions(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "notes.txt", "hello")
	configs, err := Read([]string{path})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if configs != nil {
		t.Fatalf("configs = %+v, want nil", configs)
	}
}

func TestReadReportsLastError(t *testing.T) {
	dir := t.TempDir()
	good := writeFile(t, dir, "good.conf", "good")
	missing := filepath.Join(dir, "missing.conf")
	configs, err := Read([]string{good, missing})
	if err == nil {
		t.Fatal("expected an error for the missing file")
	}
	if len(configs) != 1 || configs[0].Name != "good" {
		t.Fatalf("configs = %+v", configs)
	}
}

func TestReadMalformedZip(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "broken.zip", "not a zip")
	if _, err := Read([]string{path}); err == nil {
		t.Fatal("expected an error for a broken archive")
	}
}

func TestWriteZipRoundTrip(t *testing.T) {
	var buffer bytes.Buffer
	entries := []Entry{{Name: "alpha", Text: "a"}, {Name: "beta", Text: "b"}}
	if err := WriteZip(&buffer, entries); err != nil {
		t.Fatalf("WriteZip: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out.zip")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	configs, err := Read([]string{path})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(configs) != 2 || configs[0].Name != "alpha" || configs[0].Text != "a" ||
		configs[1].Name != "beta" || configs[1].Text != "b" {
		t.Fatalf("configs = %+v", configs)
	}
}
