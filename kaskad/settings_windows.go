package kaskad

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf/dpapi"
	"golang.org/x/sys/windows/registry"
)

const (
	settingsKey        = `Software\DEEPS KASKAD\Kaskad`
	settingsName       = "DEEPS KASKAD session"
	legacySettingsKey  = `Software\AmneziaWG\Kaskad`
	legacySettingsName = "AmneziaWG Kaskad session"
)

type Settings struct {
	Server    string
	Email     string
	Token     string
	ExpiresAt int64
	DeviceID  string
	OwnConfig Config

	// Split tunneling is a local choice: the panel serves route presets but
	// routes nothing itself. RouteConfigID guards the selection against
	// another account or another server configuration.
	RouteConfigID       int
	RouteSelection      RouteSelection
	RouteOriginalIP     []string
	SubnetRouteConfigID int
	SubnetManagedRoutes []string
	// OwnTunnelName is the last local profile name matched to this PC's
	// panel configuration, so a renamed tunnel is still found.
	OwnTunnelName string
	OwnTunnelKey  string

	MainTunnelSource string
	MainTunnelName   string
	MainTunnelKey    string
}

func LoadSettings() (s Settings, err error) {
	s, err = loadSettings(settingsKey, settingsName)
	migrating := false
	if errors.Is(err, registry.ErrNotExist) {
		s, err = loadSettings(legacySettingsKey, legacySettingsName)
		migrating = err == nil
	}
	if errors.Is(err, registry.ErrNotExist) {
		err = nil
	}
	if err == nil && s.DeviceID == "" {
		var id [16]byte
		if _, err = rand.Read(id[:]); err == nil {
			s.DeviceID = hex.EncodeToString(id[:])
			migrating = true
		}
	}
	if err == nil && migrating {
		err = s.Save()
	}
	return
}

func loadSettings(path, description string) (s Settings, err error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return s, err
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue("Settings")
	if err != nil {
		return s, err
	}
	data, err = dpapi.Decrypt(data, description)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return
}

func (s Settings) Save() error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	data, err = dpapi.Encrypt(data, settingsName)
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, settingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetBinaryValue("Settings", data)
}
