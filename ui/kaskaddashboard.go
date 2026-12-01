package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

const kaskadBrand = "DEEPS KASKAD"

func (p *kaskadPage) buildDashboard() error {
	b := kaskadUI{}
	p.SetLayout(newKaskadLayout(kDashboard))
	b.surface(p, kSurface)

	p.signInBox = b.cardFrame(p)
	signIn := b.column(p.signInBox, 24, kCard)
	if b.err == nil {
	}
	brandRow := b.row(signIn)
	if b.err == nil {
		icon, err := walk.NewIconFromResourceIdWithSize(6, walk.Size{Width: 56, Height: 56})
		if err == nil {
			image, err := walk.NewImageView(brandRow)
			if err == nil {
				image.SetMinMaxSize(walk.Size{Width: 56, Height: 56}, walk.Size{Width: 56, Height: 56})
				image.SetImage(icon)
				image.Disposing().Attach(icon.Dispose)
			} else {
				icon.Dispose()
			}
		}
	}
	b.label(brandRow, ktext("Sign in to DEEPS KASKAD", "Вход в DEEPS KASKAD"), kAccent, 19)
	b.label(signIn, ktext("Panel address", "Адрес панели"), kText, 0)
	p.server = b.input(signIn)
	b.label(signIn, ktext("Email", "Электронная почта"), kText, 0)
	p.email = b.input(signIn)
	b.label(signIn, ktext("Password", "Пароль"), kText, 0)
	p.password = b.input(signIn)
	p.login = b.button(signIn, ktext("Sign in", "Войти"), true, p.signIn)
	p.localModeBtn = b.button(signIn, ktext("Use without the panel", "Работать без панели"), false, func() {
		p.selectMainTunnel(mainTunnelLocal, "")
	})
	if b.err == nil {
		p.password.SetPasswordMode(true)
		p.server.SetCueBanner("https://panel.example.org")
	}

	p.homeView = b.page(p)
	if b.err != nil {
		return b.err
	}
	p.homeBox = p.homeView.content
	p.homeBox.Layout().SetMargins(walk.Margins{HNear: 16, VNear: 10, HFar: 16, VFar: 10})
	p.homeBox.Layout().SetSpacing(4)
	heroCard := b.cardFrame(p.homeBox)
	hero := b.frame(heroCard, kCard)
	if b.err == nil {
		hero.SetLayout(newKaskadLayout(kHomeSummary))
		size := walk.Size{Height: 84}
		heroCard.SetMinMaxSize(size, size)
	}
	info := b.frame(hero, kCard)
	if b.err == nil {
		info.SetLayout(newKaskadLayout(kHomeSummaryText))
	}
	const line = win.SS_ENDELLIPSIS | win.SS_NOPREFIX
	p.mainTunnelPicker = b.button(info, ktext("This PC  ▾", "Этот ПК  ▾"), false, p.chooseMainTunnel)
	if b.err == nil {
		p.mainTunnelPicker.SetMinMaxSize(walk.Size{}, walk.Size{})
		styleKaskadButtonMode(info, p.mainTunnelPicker, kButtonHomeTitle)
		if font, err := walk.NewFont("Segoe UI", 15, walk.FontBold); err == nil {
			p.mainTunnelPicker.SetFont(font)
			p.mainTunnelPicker.Disposing().Attach(font.Dispose)
		}
	}
	p.vpnStatus = b.textLabel(info, "", kGreen, 10, line)
	p.exitStatus = b.textLabel(info, "", kText, 0, line)
	p.handshakeStatus = b.textLabel(info, "", kMuted, 0, line)
	controls := b.column(hero, 0, kCard)
	if b.err == nil {
		controls.Layout().SetSpacing(3)
	}
	p.connect = b.button(controls, ktext("Connect", "Подключить"), true, p.toggleLocal)
	p.provision = b.button(controls, ktext("Set up this PC", "Настроить этот ПК"), true, p.setupDevice)
	buttonRow := b.row(controls)
	p.editTunnelBtn = b.button(buttonRow, ktext("Edit", "Изменить"), false, p.editLocalTunnel)
	p.refresh = b.button(buttonRow, ktext("Refresh", "Обновить"), false, p.refreshAccount)
	if b.err == nil {
		primary := walk.Size{Height: 28}
		secondary := walk.Size{Width: 72, Height: 25}
		p.connect.SetMinMaxSize(primary, primary)
		p.provision.SetMinMaxSize(primary, primary)
		styleKaskadButtonMode(buttonRow, p.refresh, kButtonQuietCard)
		p.editTunnelBtn.SetMinMaxSize(secondary, secondary)
		p.refresh.SetMinMaxSize(secondary, secondary)
	}
	p.cabinetBox = b.column(p.homeBox, 0, kSurface)
	if b.err == nil {
		p.cabinetBox.Layout().SetSpacing(4)
	}
	p.cabinet = p.buildCabinet(p.cabinetBox, &b)
	if b.err == nil {
		// Absorb spare height at the bottom so section headers stay at the top.
		walk.NewVSpacer(p.homeBox)
	}
	if p.appsView, b.err = newKaskadAppsPage(p, p, &b); b.err != nil {
		return b.err
	}
	p.appsView.SetVisible(false)
	if p.devicesBox, b.err = p.buildDevices(p, b); b.err != nil {
		return b.err
	}
	p.status = b.label(p, "", kMuted, 0)
	return b.err
}

func (p *kaskadPage) showDashboard(view int) {
	p.onDevices = view == kaskadViewDevices
	p.onApps = view == kaskadViewApps
	p.updateControls()
}

func (p *kaskadPage) updateDashboard() {
	signedIn := p.client != nil
	panel := p.panelMode()
	homeAvailable := !panel || signedIn
	p.signInBox.SetVisible(panel && !signedIn)
	p.homeView.SetVisible(homeAvailable && !p.onDevices && !p.onApps)
	if p.appsView != nil {
		p.appsView.SetVisible(homeAvailable && p.onApps)
	}
	p.devicesBox.SetVisible(panel && signedIn && p.onDevices)
	if p.renderAccount != nil {
		if signedIn {
			p.renderAccount(p.settings.Email, p.settings.Server, p.settings.ExpiresAt)
		} else {
			p.renderAccount("", "", 0)
		}
	}

	device := p.ownConfig()
	p.cabinetBox.SetVisible(panel)
	if panel {
		p.renderCabinet()
	}
	pickerText := ktext("Choose a local tunnel", "Выберите локальный туннель")
	if panel {
		pickerText = ktext("Panel profile", "Профиль от панели")
	} else if p.local != nil {
		pickerText = p.local.Name
	}
	p.mainTunnelPicker.SetToolTipText(pickerText)
	p.mainTunnelPicker.SetEnabled(!p.busy && !p.localBusy)
	p.localModeBtn.SetEnabled(!p.busy)
	p.refresh.SetVisible(panel)
	p.handshakeStatus.SetVisible(panel)
	p.provision.SetVisible(panel && IsAdmin && p.local == nil)
	p.connect.SetVisible(p.local != nil)
	if p.editTunnelBtn != nil {
		p.editTunnelBtn.SetVisible(IsAdmin && p.local != nil)
		p.editTunnelBtn.SetEnabled(!p.busy && !p.localBusy)
	}
	p.updateTitle()
	if p.renderTunnelState != nil {
		p.renderTunnelState(p.localState, p.local != nil)
	}
	started := p.localState == manager.TunnelStarted
	stopped := p.localState == manager.TunnelStopped
	p.connect.SetEnabled(!p.busy && !p.localBusy && p.local != nil && (started || stopped && (!panel || device.Enabled)))
	p.connect.SetText(ktext("Connect", "Подключить"))
	kLabelColor(p.vpnStatus, kMuted)
	switch {
	case started:
		kLabelColor(p.vpnStatus, kGreen)
		p.vpnStatus.SetText(ktext("●  VPN connected", "●  VPN подключён"))
		p.connect.SetText(ktext("Disconnect", "Отключить"))
	case p.localState == manager.TunnelStarting:
		p.vpnStatus.SetText(ktext("Connecting…", "Подключение…"))
	case p.localState == manager.TunnelStopping:
		p.vpnStatus.SetText(ktext("Disconnecting…", "Отключение…"))
	case stopped:
		if panel && !device.Enabled {
			p.vpnStatus.SetText(ktext("Profile disabled on the server", "Профиль отключён на сервере"))
		} else {
			p.vpnStatus.SetText(ktext("VPN disconnected", "VPN отключён"))
		}
	case p.local != nil:
		p.vpnStatus.SetText(ktext("VPN status unavailable", "Статус VPN недоступен"))
	case !panel && p.settings.MainTunnelName != "":
		p.vpnStatus.SetText(ktext("The selected tunnel is unavailable. Choose another.", "Выбранный туннель недоступен. Выберите другой."))
	case !panel:
		p.vpnStatus.SetText(ktext("Use a local tunnel without signing in.", "Подключайтесь через локальный туннель без входа."))
	case p.busy:
		p.vpnStatus.SetText(ktext("Checking this PC…", "Проверка этого ПК…"))
	case !IsAdmin:
		p.vpnStatus.SetText(ktext("An administrator must set up the local profile", "Локальный профиль должен настроить администратор"))
	default:
		p.vpnStatus.SetText(ktext("This PC is not set up yet", "Этот ПК ещё не настроен"))
	}
	switch {
	case !panel && p.local != nil:
		p.exitStatus.SetText(ktext("Tunnel: ", "Туннель: ") + p.local.Name)
	case !panel:
		p.exitStatus.SetText(ktext("Working without the panel", "Работа без панели"))
	case started && p.exitSummary != "":
		p.exitStatus.SetText(ktext("Current exit: ", "Текущий выход: ") + p.exitSummary)
	case started:
		p.exitStatus.SetText(ktext("Current exit: not reported", "Текущий выход: нет данных"))
	default:
		p.exitStatus.SetText(ktext("No active exit", "Нет активного выхода"))
	}
	p.exitStatus.SetToolTipText(p.exitStatus.Text())
	if elapsed := time.Since(time.Unix(device.Handshake, 0)); started && device.Handshake > 0 && elapsed >= 0 && elapsed < time.Minute {
		p.handshakeStatus.SetText(fmt.Sprintf(ktext("Last handshake: %d s ago", "Последний обмен: %d с назад"), int(elapsed/time.Second)))
	} else {
		p.handshakeStatus.SetText(handshakeText(device.Handshake))
	}
	p.status.SetVisible(panel && p.status.Text() != "")
}

func (p *kaskadPage) loadDashboardDetails() {
	client, tunnel := p.client, p.local
	key := p.settings.OwnTunnelKey
	cfg := p.ownConfig()
	p.detailsRevision++
	revision := p.detailsRevision
	if !p.panelMode() {
		p.loadManualAppRules(tunnel, p.mainTunnelKey(), revision)
		return
	}
	if client == nil || cfg.ID <= 0 {
		return
	}
	panelCtx := p.panelRequestContext()
	go func() {
		ctx, cancel := context.WithTimeout(panelCtx, 7*time.Second)
		defer cancel()
		var apps []string
		var appsKnown, vpnOnly, disabled, routeModeKnown, split bool
		var localRoutes []string
		var localConfig conf.Config
		if tunnel != nil && IsAdmin {
			if local, err := tunnel.StoredConfig(); err == nil {
				apps, vpnOnly = local.AppSelection()
				disabled = local.AppRoutingDisabled
				appsKnown = true
				localConfig = local
				routeModeKnown = len(local.Peers) == 1
				split = localRoutesAreSplit(local)
				localRoutes = localAllowedRoutes(local)
			}
		}
		subnets, err := client.Subnets(ctx, cfg.ID)
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			if p.ctx.Err() == nil && p.client == client && p.detailsRevision == revision && p.ownConfig().ID == cfg.ID {
				p.cabinet.subnets.setRows(subnets, err)
				if err == nil && routeModeKnown && !p.cabinet.subnets.draft.Dirty() {
					desired, parseErr := kaskad.SubnetPrefixes(subnets)
					if parseErr == nil {
						expected, _, routeErr := kaskad.ReconcileSubnetRoutes(localRoutes, nil, nil, desired)
						if routeErr == nil {
							shared, sharedErr := conf.NormalizeSharedSubnets(localConfig.SharedSubnets)
							normalized, desiredErr := conf.NormalizeSharedSubnets(desired)
							p.cabinet.subnets.localPending = p.cabinet.subnets.localPending ||
								!slices.Equal(localRoutes, expected) || sharedErr != nil || desiredErr != nil ||
								!slices.Equal(shared, normalized)
							p.cabinet.subnets.updateControls()
						}
					}
				}
				if p.local == tunnel && p.settings.OwnTunnelKey == key {
					p.setOwnApps(apps, appsKnown, vpnOnly, disabled)
					if p.appsView != nil {
						if appsKnown {
							p.appsView.setConfig(localConfig, key)
						} else {
							p.appsView.reset()
						}
					}
					routes := p.cabinet.routes
					if routes.key != key {
						routes.reset()
					}
					routes.profileRead, routes.profileKnown, routes.profileSplit = true, routeModeKnown, split
				}
				p.updateDashboard()
			}
		})
	}()
}

func handshakeText(epoch int64) string {
	prefix := ktext("Last handshake: ", "Последний обмен: ")
	if epoch <= 0 {
		return prefix + "—"
	}
	return prefix + time.Unix(epoch, 0).Local().Format("02.01.2006 15:04:05")
}

func (p *kaskadPage) localChanged(tunnel *manager.Tunnel, state manager.TunnelState) {
	if tunnel != nil && p.local != nil && strings.EqualFold(tunnel.Name, p.local.Name) {
		p.localState = state
		p.updateControls()
		if p.panelMode() {
			p.cabinet.exits.reloadList()
		}
	}
}

func (p *kaskadPage) toggleLocal() {
	tunnel := p.local
	key := p.mainTunnelKey()
	if tunnel == nil || key == "" || p.busy || p.localBusy {
		return
	}
	stop := p.localState == manager.TunnelStarted
	if !stop && len(p.ownApps) > 0 && !p.ownVPNOnly && !p.ownAppRoutingDisabled {
		if name := splitTunnelConflict(); name != "" {
			p.showError(errors.New(splitTunnelConflictText(name)))
			return
		}
	}
	p.localBusy = true
	p.updateControls()
	client, configID := p.client, p.ownConfig().ID
	panel := p.panelMode()
	go func() {
		var err error
		if panel && !stop && IsAdmin && p.ownVPNOnly && !p.ownAppRoutingDisabled {
			err = syncAppVPNSubnets(p.ctx, client, configID, tunnel, key)
		}
		if err == nil {
			err = tunnel.SetRunningForKey(key, !stop)
		}
		state, stateErr := tunnel.State()
		if p.ctx.Err() == nil {
			p.Synchronize(func() {
				if p.ctx.Err() != nil {
					return
				}
				p.localBusy = false
				if stateErr == nil {
					p.localChanged(tunnel, state)
				}
				if !panel {
					p.refreshMainTunnel()
				}
				p.updateControls()
				if err != nil {
					p.showError(err)
				}
			})
		}
	}()
}

// syncAppVPNSubnets refreshes the VPN-only subnet policy before connecting.
// It saves only the subnet list, never AllowedIPs, and never restarts a tunnel.
// If the panel is unreachable, the previously saved list is used.
func syncAppVPNSubnets(ctx context.Context, client *kaskad.Client, configID int, tunnel *manager.Tunnel, key string) error {
	current, err := tunnel.StoredConfig()
	if err != nil {
		return err
	}
	if !current.VPNOnlyRouting() {
		return nil
	}
	existing, err := conf.NormalizeSharedSubnets(current.SharedSubnets)
	if err != nil {
		return err
	}
	desired := existing
	if client != nil && configID > 0 {
		requestCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
		rows, panelErr := client.Subnets(requestCtx, configID)
		cancel()
		if panelErr == nil {
			prefixes, err := kaskad.SubnetPrefixes(rows)
			if err != nil {
				return err
			}
			desired, err = conf.NormalizeSharedSubnets(prefixes)
			if err != nil {
				return err
			}
		}
	}
	if slices.Equal(existing, desired) {
		return nil
	}
	return tunnel.SetSharedSubnets(key, desired)
}

func (p *kaskadPage) watchDashboard() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if p.ctx.Err() == nil {
				p.Synchronize(p.refreshDashboardStatus)
			}
		}
	}
}

func (p *kaskadPage) refreshDashboardStatus() {
	if p.ctx.Err() != nil || p.busy || p.statusBusy || !p.panelMode() || p.client == nil || p.localState != manager.TunnelStarted ||
		p.Form() == nil || !p.Form().Visible() || !win.IsWindowEnabled(p.Form().Handle()) || p.homeView == nil || !p.homeView.Visible() {
		return
	}
	client, revision := p.client, p.requestRevision
	deviceID, previousID := p.settings.DeviceID, p.settings.OwnConfig.ID
	p.statusBusy = true
	panelCtx := p.panelRequestContext()
	go func() {
		ctx, cancel := context.WithTimeout(panelCtx, 7*time.Second)
		defer cancel()
		account, err := client.Me(ctx)
		own := ownConfigFor(account, deviceID, previousID)
		var rows []kaskad.Exit
		exitErr := err
		if err == nil && own.ID > 0 {
			rows, exitErr = client.Exits(ctx, own.ID)
		}
		if p.ctx.Err() == nil {
			p.Synchronize(func() {
				if p.ctx.Err() != nil {
					return
				}
				p.statusBusy = false
				if p.client != client || p.requestRevision != revision || p.localState != manager.TunnelStarted {
					return
				}
				previous := p.ownConfig().ID
				if err == nil {
					p.setAccount(account, p.selected().ID)
					if previous != own.ID {
						p.loadDashboardDetails()
					}
				}
				p.cabinet.exits.setRows(rows, exitErr)
				p.updateControls()
			})
		}
	}()
}
