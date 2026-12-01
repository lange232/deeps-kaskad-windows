// Package tunnelfiles reads and writes the WireGuard configuration files the
// client exchanges with the user. It has no UI or Windows dependencies, so the
// native and Wails interfaces share the same parsing and archive format.
package tunnelfiles

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ConfigFile is one configuration found in the selected files. Name is the
// file name without the .conf extension.
type ConfigFile struct {
	Name string
	Text string
}

// Entry is one configuration to write into an archive.
type Entry struct {
	Name string
	Text string
}

// Read collects every .conf file from the selected paths. A .zip may contain
// several configurations in subdirectories; other file types are ignored. The
// last per-file error is returned for the caller to report, matching the native
// import flow: any read failure aborts the whole import.
//
// A nil slice without an error means no configuration files were found.
func Read(paths []string) ([]ConfigFile, error) {
	var (
		configs []ConfigFile
		lastErr error
	)
	for _, path := range paths {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".conf":
			data, err := os.ReadFile(path)
			if err != nil {
				lastErr = err
				continue
			}
			configs = append(configs, ConfigFile{
				Name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
				Text: string(data),
			})
		case ".zip":
			archive, err := zip.OpenReader(path)
			if err != nil {
				lastErr = err
				continue
			}
			for _, file := range archive.File {
				if strings.ToLower(filepath.Ext(file.Name)) != ".conf" {
					continue
				}
				reader, err := file.Open()
				if err != nil {
					lastErr = err
					continue
				}
				data, err := io.ReadAll(reader)
				reader.Close()
				if err != nil {
					lastErr = err
					continue
				}
				configs = append(configs, ConfigFile{
					Name: strings.TrimSuffix(filepath.Base(file.Name), filepath.Ext(file.Name)),
					Text: string(data),
				})
			}
			archive.Close()
		}
	}
	return configs, lastErr
}

// WriteZip writes the entries as "<name>.conf" files into a new archive.
func WriteZip(out io.Writer, entries []Entry) error {
	writer := zip.NewWriter(out)
	for _, entry := range entries {
		file, err := writer.Create(entry.Name + ".conf")
		if err != nil {
			return fmt.Errorf("create %q: %w", entry.Name, err)
		}
		if _, err := io.WriteString(file, entry.Text); err != nil {
			return fmt.Errorf("write %q: %w", entry.Name, err)
		}
	}
	return writer.Close()
}
