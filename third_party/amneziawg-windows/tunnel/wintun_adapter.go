/* SPDX-License-Identifier: MIT */

package tunnel

import (
	"encoding/binary"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"golang.org/x/crypto/blake2s"
	"golang.org/x/sys/windows"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

func createWintunInterface(config *conf.Config) (tun.Device, error) {
	primary := deterministicGUID(config)
	fallback := fallbackWintunGUID(primary)
	marker := wintunFallbackMarker(primary)
	preferFallback := false
	if marker != "" {
		_, err := os.Stat(marker)
		preferFallback = err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("Unable to read Wintun adapter preference: %v", err)
		}
	}

	requested, alternate := primary, &fallback
	if preferFallback {
		requested, alternate = alternate, requested
		log.Printf("Using saved Wintun adapter GUID %s", requested)
	}

	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
			log.Printf("Retrying Wintun creation after failure because system just booted (T+%v): %v", windows.DurationSinceBoot(), lastErr)
		}
		device, err := tun.CreateTUNWithRequestedGUID(config.Name, requested, 0)
		if err == nil {
			return device, nil
		}
		// Wintun maps STATUS_OBJECTID_NOT_FOUND during device setup to
		// ERROR_FILE_NOT_FOUND. Try the other identity at most once per start.
		if alternate != nil && errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			log.Printf("Wintun adapter %s failed: %v; trying GUID %s", requested, err, alternate)
			recovered, retryErr := tun.CreateTUNWithRequestedGUID(config.Name, alternate, 0)
			if retryErr == nil {
				if marker != "" {
					saveWintunAdapterPreference(marker, !preferFallback)
				}
				return recovered, nil
			}
			log.Printf("Wintun adapter %s failed: %v", alternate, retryErr)
			alternate = nil
		}
		lastErr = err
		if windows.DurationSinceBoot() > 4*time.Minute {
			break
		}
	}
	return nil, lastErr
}

func fallbackWintunGUID(primary *windows.GUID) windows.GUID {
	sum := blake2s.Sum256([]byte("DEEPS KASKAD Wintun fallback GUID v1:" + primary.String()))
	sum[6] = sum[6]&0x0f | 0x80
	sum[8] = sum[8]&0x3f | 0x80
	return windows.GUID{
		Data1: binary.BigEndian.Uint32(sum[:4]),
		Data2: binary.BigEndian.Uint16(sum[4:6]),
		Data3: binary.BigEndian.Uint16(sum[6:8]),
		Data4: [8]byte(sum[8:16]),
	}
}

func wintunFallbackMarker(primary *windows.GUID) string {
	root, err := conf.RootDirectory(false)
	if err != nil {
		log.Printf("Unable to locate Wintun adapter preferences: %v", err)
		return ""
	}
	return filepath.Join(root, "Wintun", primary.String()+".fallback")
}

func saveWintunAdapterPreference(marker string, preferFallback bool) {
	var err error
	if preferFallback {
		err = os.MkdirAll(filepath.Dir(marker), 0700)
		if err == nil {
			err = os.WriteFile(marker, nil, 0600)
		}
	} else {
		err = os.Remove(marker)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if err != nil {
		log.Printf("Unable to save Wintun adapter preference: %v", err)
	}
}
