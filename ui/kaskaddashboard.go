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

type dashboardDetails struct {
	exitPolicy              string
	subnets, excludedApps   int
	subnetsKnown, appsKnown bool
	subnetRows              []kaskad.Subnet
	appPaths                []string
	routeIcons              map[string]string
}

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
	if b.err == nil {
		p.password.SetPasswordMode(true)
		p.server.SetCueBanner("https://panel.example.org")
	}

	p.homeView = b.page(p)
	if b.err != nil {
		return b.err
	}
	p.homeBox = p.homeView.content
	p.homeTitle = b.label(p.homeBox, ktext("This PC", "Этот ПК"), kText, 22)
	heroCard := b.cardFrame(p.homeBox)
	p.heroCard = heroCard
	hero := b.row(heroCard)
	if b.err == nil {
		b.surface(hero, kCard)
		hero.Layout().SetMargins(walk.Margins{HNear: 16, VNear: 16, HFar: 16, VFar: 16})
		heroCard.SetMinMaxSize(walk.Size{Height: 110}, walk.Size{Height: 110})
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
	buttonRow := b.row(controls)
	p.editTunnelBtn = b.button(buttonRow, ktext("Edit", "Изменить"), false, p.editLocalTunnel)
	p.refresh = b.button(buttonRow, ktext("Refresh", "Обновить"), false, p.refreshAccount)
	if b.err == nil {
		styleKaskadButtonMode(controls, p.refresh, kButtonQuietCard)
		p.editTunnelBtn.SetMinMaxSize(walk.Size{Width: 72, Height: 30}, walk.Size{Width: 72, Height: 30})
		p.refresh.SetMinMaxSize(walk.Size{Width: 72, Height: 30}, walk.Size{Width: 72, Height: 30})
	}
	p.cabinet = p.buildCabinet(p.homeBox, &b)
	p.connectionArea = b.frame(p.homeBox, kSurface)
	if b.err == nil {
		p.connectionArea.SetLayout(newKaskadLayout(kConnectionSlide))
	}
	p.connectionMenu = b.frame(p.connectionArea, kSurface)
	if b.err == nil {
		p.connectionMenu.SetLayout(newKaskadLayout(kConnectionMenu))
	}
	if b.err == nil {
		p.exitEditor, b.err = newKaskadExitEditor(p)
	}

	if p.devicesBox, b.err = p.buildDevices(p, b); b.err != nil {
		return b.err
	}
	p.status = b.label(p, "", kMuted, 0)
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
	p.homeView.SetVisible(signedIn && !p.onDevices)
	p.devicesBox.SetVisible(signedIn && p.onDevices)
	if p.renderAccount != nil {
		if signedIn {
			p.renderAccount(p.settings.Email)
		} else {
			p.renderAccount("")
		}
	}

	device := p.ownConfig()
	p.updateCabinet()
	p.provision.SetVisible(IsAdmin && p.local == nil)
	p.connect.SetVisible(p.local != nil)
	if p.editTunnelBtn != nil {
		p.editTunnelBtn.SetVisible(IsAdmin && p.local != nil)
		p.editTunnelBtn.SetEnabled(!p.busy && !p.localBusy)
	}
	p.updateTitle()
	started := p.localState == manager.TunnelStarted
	stopped := p.localState == manager.TunnelStopped
	p.connect.SetEnabled(!p.busy && !p.localBusy && p.local != nil && (started || stopped && device.Enabled))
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
	p.status.SetVisible(p.status.Text() != "")
}

func (p *kaskadPage) loadDashboardDetails() {
	client, tunnel := p.client, p.local
	cfg := p.ownConfig()
	selection, catalog := p.settings.RouteSelection, p.routeCatalog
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
		d.routeIcons = make(map[string]string)
		if selection.Split {
			for _, preset := range catalog.Presets {
				if slices.Contains(selection.Presets, preset.ID) {
					if path, err := client.PresetIconPath(ctx, preset); err == nil && path != "" {
						d.routeIcons[preset.ID] = path
					}
				}
			}
		}
		if tunnel != nil && IsAdmin {
			if local, err := tunnel.StoredConfig(); err == nil {
				d.appsKnown, d.excludedApps = true, len(local.ExcludedApps)
				d.appPaths = local.ExcludedApps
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
			d.subnetRows = subnets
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
			if p.ctx.Err() == nil && p.client == client && p.detailsRevision == revision && p.ownConfig().ID == cfg.ID {
				p.details = d
				p.setOwnSubnets(d.subnetRows, d.subnetsKnown)
				p.setOwnApps(d.appPaths, d.appsKnown)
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
	p.configTarget = p.ownConfig().ID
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
	key := p.settings.OwnTunnelKey
	if tunnel == nil || key == "" || p.busy || p.localBusy {
		return
	}
	stop := p.localState == manager.TunnelStarted
	p.localBusy = true
	p.updateControls()
	go func() {
		err := tunnel.SetRunningForKey(key, !stop)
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
		p.Form() == nil || !p.Form().Visible() || !win.IsWindowEnabled(p.Form().Handle()) || p.homeView == nil || !p.homeView.Visible() {
		return
	}
	client, revision := p.client, p.requestRevision
	deviceID, previousID := p.settings.DeviceID, p.settings.OwnConfig.ID
	p.statusBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 7*time.Second)
		defer cancel()
		account, err := client.Me(ctx)
		own := ownConfigFor(account, deviceID, previousID)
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
				if err == nil && own.ID > 0 {
					p.setOwnExits(rows)
				} else if err != nil {
					p.failOwnExits()
				}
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
	key := p.settings.OwnTunnelKey
	if tunnel == nil || key == "" || !IsAdmin {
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
		if cfg.Interface.PrivateKey.Public().String() != key {
			return nil, errors.New(ktext("The local profile changed. Refresh the account first.", "Локальный профиль изменился. Сначала обновите данные аккаунта."))
		}
		return func() { p.saveLocalApps(tunnel, key, cfg) }, nil
	})
}

func (p *kaskadPage) saveLocalApps(tunnel *manager.Tunnel, key string, cfg conf.Config) {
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
		err := tunnel.SetAppExclusions(key, apps)
		if err != nil {
			return nil, err
		}
		return func() {
			p.status.SetText(ktext("App exclusions saved.", "Список приложений сохранён."))
			p.loadDashboardDetails()
		}, nil
	})
}
