/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package conf

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var migrating sync.Mutex
var lastMigrationTimer *time.Timer

// CopyLegacyProfiles imports the old shared store only if the new Data
// directory does not exist. Call this before opening the log or profile store.
func CopyLegacyProfiles() error {
	data, err := RootDirectory(false)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(data); !errors.Is(err, os.ErrNotExist) {
		return err
	}

	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return err
	}
	source := programFiles
	for _, directory := range []string{"AmneziaWG", "Data", "Configurations"} {
		source = filepath.Join(source, directory)
		info, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode().Type() != os.ModeDir {
			return fmt.Errorf("legacy configuration path is not a regular directory: %s", source)
		}
	}

	files, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	parent := filepath.Dir(data)
	if err := os.Mkdir(parent, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".profile-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := createProtectedDataDirectory(staging); err != nil {
		return err
	}
	destination := filepath.Join(staging, "Configurations")
	if err := os.Mkdir(destination, 0700); err != nil {
		return err
	}
	var copyErrors error
	// Prefer the encrypted copy when both forms of a legacy profile exist.
	for _, suffix := range []string{configFileSuffix, configFileUnencryptedSuffix} {
		for _, file := range files {
			if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), suffix) {
				continue
			}
			name, err := NameFromPath(file.Name())
			if err != nil {
				continue
			}
			if err := copyLegacyProfile(source, destination, name, suffix); err != nil {
				copyErrors = errors.Join(copyErrors, fmt.Errorf("copy legacy profile %q: %w", name, err))
			}
		}
		if copyErrors != nil {
			return copyErrors
		}
	}
	// Publish only the complete copy, without replacing an existing Data directory.
	from, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(data)
	if err != nil {
		return err
	}
	err = windows.MoveFile(from, to)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return nil
	}
	return err
}

func copyLegacyProfile(source, destination, name, suffix string) error {
	for _, existingSuffix := range []string{configFileSuffix, configFileUnencryptedSuffix} {
		_, err := os.Lstat(filepath.Join(destination, name+existingSuffix))
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	filename := name + suffix
	data, err := os.ReadFile(filepath.Join(source, filename))
	if err != nil {
		return err
	}
	return writeLockedDownFile(filepath.Join(destination, filename), false, data)
}

type MigrationCallback func(name, oldPath, newPath string)

func MigrateUnencryptedConfigs(migrated MigrationCallback) { migrateUnencryptedConfigs(3, migrated) }

func migrateUnencryptedConfigs(sharingBase int, migrated MigrationCallback) {
	if migrated == nil {
		migrated = func(_, _, _ string) {}
	}
	migrating.Lock()
	defer migrating.Unlock()
	configFileDir, err := tunnelConfigurationsDirectory()
	if err != nil {
		return
	}
	files, err := os.ReadDir(configFileDir)
	if err != nil {
		return
	}
	ignoreSharingViolations := false
	for _, file := range files {
		path := filepath.Join(configFileDir, file.Name())
		name := filepath.Base(file.Name())
		if len(name) <= len(configFileUnencryptedSuffix) || !strings.HasSuffix(name, configFileUnencryptedSuffix) {
			continue
		}
		if !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		if info.Mode().Perm()&0444 == 0 {
			continue
		}

		var bytes []byte
		var config *Config
		var newPath string
		// We don't use os.ReadFile, because we actually want RDWR, so that we can take advantage
		// of Windows file locking for ensuring the file is finished being written.
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				if ignoreSharingViolations {
					continue
				} else if sharingBase > 0 {
					if lastMigrationTimer != nil {
						lastMigrationTimer.Stop()
					}
					lastMigrationTimer = time.AfterFunc(time.Second/time.Duration(sharingBase*sharingBase), func() { migrateUnencryptedConfigs(sharingBase-1, migrated) })
					ignoreSharingViolations = true
					continue
				}
			}
			goto error
		}
		bytes, err = io.ReadAll(f)
		f.Close()
		if err != nil {
			goto error
		}
		config, err = FromWgQuickWithUnknownEncoding(string(bytes), strings.TrimSuffix(name, configFileUnencryptedSuffix))
		if err != nil {
			goto error
		}
		err = config.Save(false)
		if err != nil {
			goto error
		}
		err = os.Remove(path)
		if err != nil {
			goto error
		}
		newPath, err = config.Path()
		if err != nil {
			goto error
		}
		migrated(config.Name, path, newPath)
		continue
	error:
		log.Printf("Unable to ingest and encrypt %#q: %v", path, err)
	}
}
