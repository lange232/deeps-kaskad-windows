package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
)

const kaskadBrand = "DEEPS KASKAD"

type dashboardDetails struct {
	exitPolicy              string
	subnets, excludedApps   int
	subnetsKnown, appsKnown bool
}

func (p *kaskadPage) buildDashboard() error {
	b := kaskadUI{}
	p.SetLayout(newKaskadLayout(kDashboard))
	b.surface(p, kSurface)

	p.signInBox = b.cardFrame(p)
	signIn := b.column(p.signInBox, 24, kCard)
	if b.err == nil {
		roundKaskadWindow(signIn, kCardRadius-1)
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
	if b.err == nil {
		p.password.SetPasswordMode(true)
		p.server.SetCueBanner("https://panel.example.org")
	}

	p.homeBox = b.column(p, 24, kSurface)
	b.label(p.homeBox, ktext("This PC", "Этот ПК"), kText, 22)
	heroCard := b.cardFrame(p.homeBox)
	hero := b.row(heroCard)
	if b.err == nil {
		b.surface(hero, kCard)
		roundKaskadWindow(hero, kCardRadius-1)
		hero.Layout().SetMargins(walk.Margins{HNear: 16, VNear: 16, HFar: 16, VFar: 16})
		heroCard.SetMinMaxSize(walk.Size{Height: 113}, walk.Size{Height: 113})
	}
	info := b.column(hero, 0, kCard)
	p.vpnStatus = b.label(info, "", kGreen, 13)
	p.exitStatus = b.label(info, "", kText, 0)
	p.handshakeStatus = b.label(info, "", kMuted, 0)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(hero)
	}
	controls := b.column(hero, 0, kCard)
	if b.err == nil {
		controls.SetMinMaxSize(walk.Size{Width: 151}, walk.Size{Width: 151})
	}
	p.connect = b.button(controls, ktext("Connect", "Подключить"), true, p.toggleLocal)
	p.provision = b.button(controls, ktext("Set up this PC", "Настроить этот ПК"), true, p.setupDevice)
	p.refresh = b.button(controls, ktext("Refresh", "Обновить"), false, p.refreshAccount)
	if b.err == nil {
		styleKaskadButtonMode(controls, p.refresh, kButtonQuietCard)
		_, b.err = walk.NewVSpacerFixed(p.homeBox, 4)
	}
	p.connectionArea = b.frame(p.homeBox, kSurface)
	if b.err == nil {
		p.connectionArea.SetLayout(newKaskadLayout(kConnectionSlide))
	}
	p.connectionMenu = b.frame(p.connectionArea, kSurface)
	if b.err == nil {
		p.connectionMenu.SetLayout(newKaskadLayout(kConnectionMenu))
	}
	b.label(p.connectionMenu, ktext("CONNECTION SETTINGS", "НАСТРОЙКИ ПОДКЛЮЧЕНИЯ"), kMuted, 9)
	settingsCard := b.cardFrame(p.connectionMenu)
	settingsRows := b.column(settingsCard, 0, kCardStroke)
	if b.err == nil {
		roundKaskadWindow(settingsRows, kCardRadius-1)
		settingsRows.Layout().SetSpacing(1)
	}
	p.homeExits = b.settingsRow(settingsRows, ktext("Internet exits", "Интернет-выходы"), kButtonExits, p.openOwnExits)
	p.homeSubnets = b.settingsRow(settingsRows, ktext("Subnets", "Подсети"), kButtonSubnets, p.openOwnSubnets)
	p.editApps = b.settingsRow(settingsRows, ktext("Apps outside the VPN", "Приложения мимо VPN"), kButtonApps, p.pickLocalApps)
	if b.err == nil {
		p.exitEditor, b.err = newKaskadExitEditor(p)
	}

	p.devicesBox = b.column(p, 18, kSurface)
	b.label(p.devicesBox, ktext("Devices", "Устройства"), kText, 22)
	p.configs = b.combo(p.devicesBox)
	p.devicesStatus = b.label(p.devicesBox, "", kMuted, 0)
	for _, action := range []struct {
		text string
		run  func()
	}{
		{ktext("Internet exits", "Интернет-выходы"), p.manageExits},
		{ktext("Subnets", "Подсети"), p.manageSubnets},
		{ktext("Traffic history (24 h)", "История трафика (24 ч)"), p.showTraffic},
		{ktext("Enable / disable on server…", "Включить / отключить на сервере…"), p.toggleConfig},
		{ktext("Delete from server…", "Удалить с сервера…"), p.deleteConfig},
	} {
		p.configActions = append(p.configActions, b.button(p.devicesBox, action.text, false, func() {
			p.configTarget = 0
			action.run()
		}))
	}
	row := b.row(p.devicesBox)
	b.button(row, ktext("Refresh", "Обновить"), false, p.refreshAccount)
	p.logout = b.button(row, ktext("Sign out", "Выйти из аккаунта"), false, p.signOut)
	b.spacer(p.devicesBox)
	p.status = b.label(p, "", kMuted, 0)
	if b.err == nil {
		p.configs.CurrentIndexChanged().Attach(p.updateControls)
	}
	return b.err
}

func (p *kaskadPage) showDashboard(devices bool) {
	p.onDevices = devices
	p.configTarget = 0
	p.updateControls()
}

func (p *kaskadPage) updateDashboard() {
	signedIn := p.client != nil
	p.signInBox.SetVisible(!signedIn)
	p.homeBox.SetVisible(signedIn && !p.onDevices)
	p.devicesBox.SetVisible(signedIn && p.onDevices)
	if p.renderAccount != nil {
		if signedIn {
			p.renderAccount(p.settings.Email)
		} else {
			p.renderAccount("")
		}
	}

	device := ownConfig(p.account, p.settings.DeviceID)
	p.provision.SetVisible(IsAdmin && p.local == nil)
	p.connect.SetVisible(p.local != nil)
	started := p.localState == manager.TunnelStarted
	stopped := p.localState == manager.TunnelStopped
	p.connect.SetEnabled(!p.localBusy && p.local != nil && (started || stopped && device.Enabled))
	p.homeExits.SetEnabled(!p.busy && device.ID > 0)
	p.homeSubnets.SetEnabled(!p.busy && device.ID > 0)
	p.editApps.SetEnabled(!p.busy && !p.localBusy && IsAdmin && p.local != nil)
	updateDashboardRow(p.homeExits, ktext("Internet exits", "Интернет-выходы"), p.details.exitPolicy)
	subnets, apps := "", ""
	if p.details.subnetsKnown {
		subnets = fmt.Sprintf(ktext("Enabled: %d", "Включено: %d"), p.details.subnets)
	}
	if p.details.appsKnown {
		apps = fmt.Sprintf(ktext("Excluded: %d", "Исключено: %d"), p.details.excludedApps)
	}
	updateDashboardRow(p.homeSubnets, ktext("Subnets", "Подсети"), subnets)
	updateDashboardRow(p.editApps, ktext("Apps outside the VPN", "Приложения мимо VPN"), apps)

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
		if !device.Enabled {
			p.vpnStatus.SetText(ktext("Profile disabled on the server", "Профиль отключён на сервере"))
		} else {
			p.vpnStatus.SetText(ktext("VPN disconnected", "VPN отключён"))
		}
	case p.local != nil:
		p.vpnStatus.SetText(ktext("VPN status unavailable", "Статус VPN недоступен"))
	case p.busy:
		p.vpnStatus.SetText(ktext("Checking this PC…", "Проверка этого ПК…"))
	case !IsAdmin:
		p.vpnStatus.SetText(ktext("An administrator must set up the local profile", "Локальный профиль должен настроить администратор"))
	default:
		p.vpnStatus.SetText(ktext("This PC is not set up yet", "Этот ПК ещё не настроен"))
	}
	switch {
	case started && p.exitSummary != "":
		p.exitStatus.SetText(ktext("Current exit: ", "Текущий выход: ") + p.exitSummary)
	case started:
		p.exitStatus.SetText(ktext("Current exit: not reported", "Текущий выход: нет данных"))
	default:
		p.exitStatus.SetText(ktext("No active exit", "Нет активного выхода"))
	}
	if elapsed := time.Since(time.Unix(device.Handshake, 0)); started && device.Handshake > 0 && elapsed >= 0 && elapsed < time.Minute {
		p.handshakeStatus.SetText(fmt.Sprintf(ktext("Last handshake: %d s ago", "Последний обмен: %d с назад"), int(elapsed/time.Second)))
	} else {
		p.handshakeStatus.SetText(handshakeText(device.Handshake))
	}
	selected := p.selected()
	if selected.ID > 0 {
		p.devicesStatus.SetText(ktext("Upload: ", "Отправлено: ") + transferText(selected.RX) + "  ·  " +
			ktext("Download: ", "Получено: ") + transferText(selected.TX) + "\n" + handshakeText(selected.Handshake))
	} else {
		p.devicesStatus.SetText(ktext("No profiles to display", "Нет профилей для отображения"))
	}
	p.status.SetVisible(p.status.Text() != "")
}

func updateDashboardRow(button *walk.PushButton, label, detail string) {
	if detail != "" {
		label += "\t" + detail
	}
	if button.Text() != label {
		button.SetText(label)
	}
}

func (p *kaskadPage) loadDashboardDetails() {
	client, tunnel := p.client, p.local
	cfg := ownConfig(p.account, p.settings.DeviceID)
	p.detailsRevision++
	revision := p.detailsRevision
	if client == nil || cfg.ID <= 0 {
		p.details = dashboardDetails{}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 7*time.Second)
		defer cancel()
		var d dashboardDetails
		if tunnel != nil && IsAdmin {
			if local, err := tunnel.StoredConfig(); err == nil {
				d.appsKnown, d.excludedApps = true, len(local.ExcludedApps)
			}
		}
		if exits, err := client.Exits(ctx, cfg.ID); err == nil && len(exits) > 0 {
			d.exitPolicy = ktext("Automatic", "Автоматически")
			for _, exit := range exits {
				if exit.Pinned {
					d.exitPolicy = exit.Name
					break
				}
			}
		}
		if subnets, err := client.Subnets(ctx, cfg.ID); err == nil {
			d.subnetsKnown = true
			for _, subnet := range subnets {
				if subnet.Enabled {
					d.subnets++
				}
			}
		}
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			if p.ctx.Err() == nil && p.client == client && p.detailsRevision == revision && ownConfig(p.account, p.settings.DeviceID).ID == cfg.ID {
				p.details = d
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

func (p *kaskadPage) openOwnSubnets() {
	p.configTarget = ownConfig(p.account, p.settings.DeviceID).ID
	if p.configTarget == 0 {
		return
	}
	p.manageSubnets()
}

func (p *kaskadPage) localChanged(tunnel *manager.Tunnel, state manager.TunnelState) {
	if tunnel != nil && p.local != nil && strings.EqualFold(tunnel.Name, p.local.Name) {
		p.localState = state
		p.updateControls()
		if p.exitEditor.open {
			p.exitEditor.reloadList()
		}
	}
}

func (p *kaskadPage) toggleLocal() {
	tunnel := p.local
	if tunnel == nil || p.localBusy {
		return
	}
	stop := p.localState == manager.TunnelStarted
	p.localBusy = true
	p.updateControls()
	go func() {
		var err error
		if stop {
			err = tunnel.Stop()
		} else {
			err = tunnel.Start()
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
				p.updateControls()
				if err != nil {
					p.showError(err)
				}
			})
		}
	}()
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
	if p.ctx.Err() != nil || p.busy || p.statusBusy || p.client == nil || p.localState != manager.TunnelStarted ||
		p.Form() == nil || !p.Form().Visible() || !p.homeBox.Visible() {
		return
	}
	client, revision := p.client, p.requestRevision
	deviceID := p.settings.DeviceID
	p.statusBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 7*time.Second)
		defer cancel()
		account, err := client.Me(ctx)
		own := ownConfig(account, deviceID)
		var rows []kaskad.Exit
		if own.ID > 0 {
			rows, _ = client.Exits(ctx, own.ID)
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
				p.exitSummary = kaskadCurrentExitLabel(rows)
				p.exitEditor.refreshLive(rows, own.ID)
				if err == nil {
					p.setAccount(account, p.selected().ID)
				}
				p.updateControls()
			})
		}
	}()
}

func (p *kaskadPage) pickLocalApps() {
	tunnel := p.local
	if tunnel == nil || !IsAdmin {
		return
	}
	if p.localState != manager.TunnelStopped {
		p.showError(errors.New(ktext("Disconnect the VPN before editing app exclusions.", "Отключите VPN, прежде чем менять список приложений.")))
		return
	}
	p.run(func() (func(), error) {
		cfg, err := tunnel.StoredConfig()
		if err != nil {
			return nil, err
		}
		return func() { p.saveLocalApps(tunnel, cfg) }, nil
	})
}

func (p *kaskadPage) saveLocalApps(tunnel *manager.Tunnel, cfg conf.Config) {
	apps, err := pickExcludedApps(p.Form(), cfg.ExcludedApps)
	if err != nil {
		p.showError(err)
		return
	}
	if apps == nil {
		return
	}
	cfg.ExcludedApps = apps
	if err := cfg.ValidateAppExclusions(); err != nil {
		p.showError(err)
		return
	}
	p.run(func() (func(), error) {
		err := tunnel.SetAppExclusions(apps)
		if err != nil {
			return nil, err
		}
		return func() {
			p.status.SetText(ktext("App exclusions saved.", "Список приложений сохранён."))
			p.loadDashboardDetails()
		}, nil
	})
}
