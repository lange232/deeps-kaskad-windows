//go:build windows

// Package provision holds the panel account and local-profile rules shared by
// the native and Wails interfaces: finding this PC's configuration, matching
// it to a local tunnel and remembering the result.
package provision

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

var russian = sync.OnceValue(l18n.IsRussian)

// ktext picks the string for the interface language.
func ktext(en, ru string) string {
	if russian() {
		return ru
	}
	return en
}

// Profiles is the set of local tunnels and their public keys.
type Profiles struct {
	Tunnels []manager.Tunnel
	Keys    map[string]string
}

// ReadProfiles enumerates local tunnels and their public keys.
func ReadProfiles() (Profiles, error) {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return Profiles{}, err
	}
	profiles := Profiles{Tunnels: tunnels, Keys: make(map[string]string, len(tunnels))}
	for i := range tunnels {
		if key, err := tunnels[i].PublicKey(); err == nil {
			profiles.Keys[tunnels[i].Name] = key
		}
	}
	return profiles, nil
}

// Match finds the tunnel with the given public key. The preferred name only
// breaks ties between profiles already verified by key.
func (profiles Profiles) Match(key, preferred string) *manager.Tunnel {
	if key == "" {
		return nil
	}
	var match *manager.Tunnel
	for i := range profiles.Tunnels {
		tunnel := &profiles.Tunnels[i]
		if profiles.Keys[tunnel.Name] != key {
			continue
		}
		if strings.EqualFold(tunnel.Name, preferred) {
			return tunnel
		}
		if match == nil {
			match = tunnel
		}
	}
	return match
}

// DownloadPanelProfile downloads and parses one panel configuration.
func DownloadPanelProfile(ctx context.Context, client *kaskad.Client, id int) (*conf.Config, error) {
	text, err := client.Download(ctx, id)
	if err != nil {
		return nil, err
	}
	profile, err := conf.FromWgQuick(text, "kaskad-key")
	if err != nil {
		return nil, errors.New(l18n.Sprintf("The panel returned an invalid VPN profile."))
	}
	return profile, nil
}

// FindOwnConfig identifies this PC's configuration by matching panel profiles
// to local public keys, for installations where the device id was lost.
func (profiles Profiles) FindOwnConfig(ctx context.Context, client *kaskad.Client, account kaskad.Account) (kaskad.Config, *conf.Config, error) {
	var matched kaskad.Config
	var profile *conf.Config
	if len(profiles.Keys) == 0 {
		return matched, nil, nil
	}
	for _, config := range account.Configs {
		candidate, err := DownloadPanelProfile(ctx, client, config.ID)
		if err != nil {
			var failure *kaskad.HTTPError
			if errors.As(err, &failure) && (failure.Status == 400 || failure.Status == 404) {
				continue
			}
			return kaskad.Config{}, nil, err
		}
		if profiles.Match(candidate.Interface.PrivateKey.Public().String(), "") != nil {
			if matched.ID != 0 {
				return kaskad.Config{}, nil, errors.New(ktext("More than one panel configuration matches a local profile.",
					"Несколько конфигураций панели совпадают с локальными профилями."))
			}
			matched, profile = config, candidate
		}
	}
	return matched, profile, nil
}

// Resolve finds or imports the local tunnel for a panel configuration. When
// allowImport is false it only looks for an existing profile.
func (profiles Profiles) Resolve(ctx context.Context, client *kaskad.Client, config kaskad.Config, settings kaskad.Settings, downloaded *conf.Config, allowImport bool) (*manager.Tunnel, string, error) {
	if config.ID <= 0 {
		return nil, "", nil
	}
	key, hint := "", ""
	if config.ID == settings.OwnConfig.ID {
		key, hint = settings.OwnTunnelKey, settings.OwnTunnelName
	}
	local := profiles.Match(key, hint)
	if local != nil || client == nil {
		return local, key, nil
	}
	if downloaded == nil {
		var err error
		downloaded, err = DownloadPanelProfile(ctx, client, config.ID)
		if err != nil {
			return nil, key, err
		}
	}
	key = downloaded.Interface.PrivateKey.Public().String()
	if hint == "" {
		hint = LegacyTunnelName(client.Server(), config.ID)
	}
	local = profiles.Match(key, hint)
	if local != nil || !allowImport {
		return local, key, nil
	}
	if i := downloaded.Interface; i.PreUp != "" || i.PostUp != "" || i.PreDown != "" || i.PostDown != "" {
		return nil, key, errors.New(l18n.Sprintf("The downloaded VPN profile contains scripts and was not imported."))
	}
	used := make(map[string]bool, len(profiles.Tunnels))
	for _, tunnel := range profiles.Tunnels {
		used[strings.ToLower(tunnel.Name)] = true
	}
	name := kaskad.PanelLabel(client.Server())
	if used[strings.ToLower(name)] || !conf.TunnelNameIsValid(name) {
		base := LegacyTunnelName(client.Server(), config.ID)
		name = base
		for suffix := 2; used[strings.ToLower(name)]; suffix++ {
			name = base + "-" + strconv.Itoa(suffix)
		}
	}
	downloaded.Name = name
	tunnel, err := manager.IPCClientImportNewTunnel(downloaded)
	if err != nil {
		return nil, key, err
	}
	return &tunnel, key, nil
}

// LocalTunnelState returns the state of a tunnel, or Unknown when there is no
// tunnel or the manager cannot report it.
func LocalTunnelState(tunnel *manager.Tunnel) manager.TunnelState {
	if tunnel == nil {
		return manager.TunnelUnknown
	}
	state, _ := tunnel.State()
	return state
}

// LocalTunnelName returns the tunnel name, or an empty string for no tunnel.
func LocalTunnelName(tunnel *manager.Tunnel) string {
	if tunnel == nil {
		return ""
	}
	return tunnel.Name
}
