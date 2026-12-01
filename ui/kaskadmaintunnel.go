package ui

import (
	"context"
	"errors"
	"strings"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/provision"
)

const (
	mainTunnelLocal = "local"
	mainTunnelPanel = "panel"
)

func (p *kaskadPage) panelMode() bool {
	switch p.settings.MainTunnelSource {
	case mainTunnelPanel:
		return true
	case mainTunnelLocal:
		return false
	default:
		return p.client != nil
	}
}

func (p *kaskadPage) panelTunnelName() string {
	return p.settings.OwnTunnelName
}

func (p *kaskadPage) primaryTunnelName() string {
	if p.panelMode() {
		return p.settings.OwnTunnelName
	}
	return p.settings.MainTunnelName
}

func (p *kaskadPage) mainTunnelKey() string {
	if p.panelMode() {
		return p.settings.OwnTunnelKey
	}
	return p.settings.MainTunnelKey
}

func (p *kaskadPage) updatePanelContext() {
	if p.cancelPanel != nil {
		p.cancelPanel()
		p.panelCtx, p.cancelPanel = nil, nil
	}
	if p.panelMode() {
		p.panelCtx, p.cancelPanel = context.WithCancel(p.ctx)
	}
}

func (p *kaskadPage) panelRequestContext() context.Context {
	if p.panelCtx != nil {
		return p.panelCtx
	}
	return p.ctx
}

func (p *kaskadPage) refreshMainTunnel() {
	if p.panelMode() || p.busy || p.localBusy {
		return
	}
	name, key := p.settings.MainTunnelName, p.settings.MainTunnelKey
	if name == "" || key == "" {
		return
	}
	tunnel := &manager.Tunnel{Name: name}
	currentKey, err := tunnel.PublicKey()
	if err != nil || currentKey != key {
		if p.local != nil {
			p.local, p.localState = nil, manager.TunnelUnknown
			p.loadDashboardDetails()
			p.updateControls()
		}
		return
	}
	p.local, p.localState = tunnel, provision.LocalTunnelState(tunnel)
	p.loadDashboardDetails()
	p.updateControls()
}

func (p *kaskadPage) loadManualAppRules(tunnel *manager.Tunnel, key string, revision uint64) {
	if tunnel == nil || !IsAdmin {
		p.setOwnApps(nil, false, false, false)
		p.appsBlock.reset()
		return
	}
	go func() {
		cfg, err := tunnel.StoredConfig()
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			if p.ctx.Err() != nil || p.panelMode() || p.detailsRevision != revision || p.local != tunnel {
				return
			}
			if err != nil || cfg.Interface.PrivateKey.Public().String() != key {
				p.setOwnApps(nil, false, false, false)
				p.appsBlock.reset()
				return
			}
			apps, vpnOnly := cfg.AppSelection()
			p.setOwnApps(apps, true, vpnOnly, cfg.AppRoutingDisabled)
			p.appsBlock.setConfig(cfg, key)
			p.updateControls()
		})
	}()
}

func (p *kaskadPage) selectMainTunnel(source, name string) {
	if p.busy || p.localBusy {
		return
	}
	panel := source == mainTunnelPanel
	var key string
	if !panel && name != "" {
		tunnel := manager.Tunnel{Name: name}
		var err error
		key, err = tunnel.PublicKey()
		if err != nil {
			p.showError(err)
			return
		}
		if key == "" {
			p.showError(errors.New(ktext("Could not read the selected tunnel's public key.",
				"Не удалось прочитать открытый ключ выбранного туннеля.")))
			return
		}
	}
	if panel == p.panelMode() && (panel || (strings.EqualFold(name, p.settings.MainTunnelName) && key == p.settings.MainTunnelKey)) {
		return
	}
	if p.appsBlock.dirty && !p.confirm(ktext("Discard unsaved application routing changes and switch tunnels?",
		"Сменить основной туннель и сбросить неприменённые изменения маршрутизации приложений?")) {
		return
	}
	settings := p.settings
	settings.MainTunnelSource = source
	if !panel && name != "" {
		settings.MainTunnelName, settings.MainTunnelKey = name, key
	}
	if err := settings.Save(); err != nil {
		p.showError(errors.New(ktext("Could not save the selected tunnel: ", "Не удалось сохранить выбор туннеля: ") + err.Error()))
		return
	}
	p.settings = settings
	p.updatePanelContext()
	p.requestRevision++
	p.detailsRevision++
	p.routeRevision++
	p.local, p.localState, p.exitSummary = nil, manager.TunnelUnknown, ""
	p.setOwnApps(nil, false, false, false)
	p.appsBlock.reset()
	p.status.SetText("")
	p.onDevices = false
	p.updateControls()
	if panel && p.client != nil {
		if p.account.Email == "" && settings.OwnConfig.ID > 0 {
			p.setAccount(kaskad.Account{Email: settings.Email, Configs: []kaskad.Config{settings.OwnConfig}}, settings.OwnConfig.ID)
		}
		p.refreshAccountQuiet()
	} else {
		p.refreshMainTunnel()
	}
}
