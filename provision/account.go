package provision

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"deepskaskad/windows/kaskad"
)

// OwnConfig returns the configuration whose device id matches this PC.
func OwnConfig(account kaskad.Account, device string) kaskad.Config {
	for _, config := range account.Configs {
		if device != "" && strings.EqualFold(config.DeviceID, device) {
			return config
		}
	}
	return kaskad.Config{}
}

// ConfigByID returns the configuration with the given panel id.
func ConfigByID(account kaskad.Account, id int) kaskad.Config {
	if id <= 0 {
		return kaskad.Config{}
	}
	for _, config := range account.Configs {
		if config.ID == id {
			return config
		}
	}
	return kaskad.Config{}
}

// OwnConfigFor finds this PC's configuration: by the device id first, then by
// the id stored at the last successful match.
func OwnConfigFor(account kaskad.Account, device string, previousID int) kaskad.Config {
	config := OwnConfig(account, device)
	if config.ID == 0 {
		config = ConfigByID(account, previousID)
	}
	return config
}

// LegacyTunnelName is the hash-based name older builds used; it is still
// checked so existing installations keep their tunnel.
func LegacyTunnelName(server string, id int) string {
	origin := sha256.Sum256([]byte(strings.ToLower(server)))
	return fmt.Sprintf("Kaskad-%x-%s", origin[:5], strconv.FormatInt(int64(id), 36))
}

// RememberDevice stores the resolved panel configuration and tunnel identity,
// dropping selections that belong to a different configuration. The tunnel
// name is empty when no local profile was found.
func RememberDevice(settings *kaskad.Settings, config kaskad.Config, tunnelName, key string) {
	keyChanged := key != "" && settings.OwnTunnelKey != "" && key != settings.OwnTunnelKey
	if settings.OwnConfig.ID != config.ID || keyChanged {
		settings.OwnTunnelName, settings.OwnTunnelKey = "", ""
	}
	if config.ID != settings.RouteConfigID || keyChanged {
		settings.RouteConfigID, settings.RouteOriginalIP = 0, nil
		settings.RouteSelection = kaskad.RouteSelection{}
	}
	if config.ID != settings.SubnetRouteConfigID || keyChanged {
		settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = 0, nil
	}
	if pending := settings.PendingSubnetRoutes; pending != nil && (config.ID != pending.ConfigID || keyChanged || key != "" && key != pending.Key) {
		settings.PendingSubnetRoutes = nil
	}
	settings.OwnConfig = config
	if key != "" {
		settings.OwnTunnelKey = key
	}
	if tunnelName != "" {
		settings.OwnTunnelName = tunnelName
	}
}
