package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

type kaskadPage struct {
	*walk.Composite
	ctx                                          context.Context
	settings                                     kaskad.Settings
	client                                       *kaskad.Client
	server                                       *walk.LineEdit
	email                                        *walk.LineEdit
	password                                     *walk.LineEdit
	status                                       *walk.TextLabel
	login, logout                                *walk.PushButton
	refresh                                      *walk.PushButton
	provision                                    *walk.PushButton
	account                                      kaskad.Account
	busy                                         bool
	localBusy, statusBusy                        bool
	requestRevision                              uint64
	storageOK                                    bool
	signInBox, devicesBox, cabinetBox            *walk.Composite
	homeBox                                      *walk.Composite
	onDevices                                    bool
	vpnStatus, exitStatus, handshakeStatus       *walk.TextLabel
	homeTitle                                    *walk.TextLabel
	deviceList                                   *deviceList
	deviceCount, deviceName, deviceThisPC        *walk.TextLabel
	deviceState, deviceRemote                    *walk.TextLabel
	deviceExits, deviceInternet, deviceNote      *walk.TextLabel
	deviceAdd, deviceAddCancel, deviceRefresh    *walk.PushButton
	deviceSave, deviceExitsBtn, deviceSubnetsBtn *walk.PushButton
	deviceTrafficBtn, deviceToggle, deviceDelete *walk.PushButton
	selectedDeviceID                             int
	devicesBusy                                  bool
	connect                                      *walk.PushButton
	editTunnelBtn                                *walk.PushButton
	localModeBtn                                 *walk.PushButton
	panelCtx                                     context.Context
	cancelPanel                                  context.CancelFunc
	local                                        *manager.Tunnel
	localState                                   manager.TunnelState
	exitSummary                                  string
	renderAccount                                func(email, server string, expiresAt int64)
	renderTitle                                  func(string)
	renderTunnelState                            func(manager.TunnelState, bool)
	titleText                                    string
	retryPending                                 bool
	detailsRevision                              uint64
	routeCatalog                                 kaskad.PresetCatalog
	routeETag                                    string
	routeIcons                                   map[string]string
	routeRevision                                uint64
	ownApps                                      []string
	ownVPNOnly                                   bool
	ownAppRoutingDisabled                        bool
	appsBlock                                    *kaskadAppsPage
	homeView                                     *kaskadPageView
	cabinet                                      *kaskadCabinet
}

func newKaskadPage(parent walk.Container) (*kaskadPage, error) {
	page, err := walk.NewComposite(parent)
	if err != nil {
		return nil, err
	}
	var disposables walk.Disposables
	defer disposables.Treat()
	disposables.Add(page)
	p := &kaskadPage{Composite: page, localState: manager.TunnelUnknown}
	ctx, cancel := context.WithCancel(context.Background())
	p.ctx = ctx
	p.Disposing().Attach(func() {
		cancel()
		if p.cancelPanel != nil {
			p.cancelPanel()
		}
	})
	if err = p.buildDashboard(); err != nil {
		return nil, err
	}
	p.updateControls()
	disposables.Spare()
	return p, nil
}

func (p *kaskadPage) loadSettings() {
	settings, err := kaskad.LoadSettings()
	p.settings = settings
	p.storageOK = err == nil
	if err != nil {
		p.status.SetText(ktext("Could not open secure settings.", "Не удалось открыть защищённые настройки."))
	} else {
		p.server.SetText(p.settings.Server)
		p.email.SetText(p.settings.Email)
		if p.settings.Token != "" && p.settings.ExpiresAt > time.Now().Unix() {
			p.client, _ = kaskad.New(p.settings.Server, p.settings.Token)
		}
		if p.client == nil {
			p.status.SetText(ktext("Sign in with your panel account.", "Войдите с аккаунтом панели."))
		} else {
			p.routeCatalog, p.routeETag = loadOwnRouteCatalog(p.settings)
			p.status.SetText(ktext("Loading saved session…", "Загрузка сохранённого сеанса…"))
			if cfg := p.settings.OwnConfig; cfg.ID > 0 {
				p.setAccount(kaskad.Account{Email: p.settings.Email, Configs: []kaskad.Config{cfg}}, cfg.ID)
			}
		}
	}
	p.updatePanelContext()
	p.refreshMainTunnel()
	p.updateControls()
	go p.watchDashboard()
}

func kaskadRow(parent walk.Container) (*walk.Composite, error) {
	row, err := walk.NewComposite(parent)
	if err == nil {
		row.SetLayout(walk.NewHBoxLayout())
		row.Layout().SetMargins(walk.Margins{})
	}
	return row, err
}

func kaskadButton(parent walk.Container, text string, clicked func()) (*walk.PushButton, error) {
	button, err := walk.NewPushButton(parent)
	if err == nil {
		button.SetText(text)
		button.Clicked().Attach(clicked)
	}
	return button, err
}

func (p *kaskadPage) selected() kaskad.Config {
	return configByID(p.account, p.selectedDeviceID)
}

func (p *kaskadPage) ownConfig() kaskad.Config {
	return ownConfigFor(p.account, p.settings.DeviceID, p.settings.OwnConfig.ID)
}

// localName is the local configuration's tunnel name, shown as the page and
// navigation title.
func (p *kaskadPage) localName() string {
	if p.local != nil {
		return p.local.Name
	}
	return ""
}

func (p *kaskadPage) updateTitle() {
	name := p.settings.MainTunnelName
	if p.panelMode() {
		name = p.settings.OwnTunnelName
		if name == "" && p.local != nil {
			name = p.local.Name
		}
	}
	if name == "" {
		name = ktext("No tunnel selected", "Туннель не выбран")
	}
	if name == p.titleText {
		return
	}
	p.titleText = name
	if p.homeTitle != nil {
		p.homeTitle.SetText(name)
		p.homeTitle.SetToolTipText(name)
	}
	if p.renderTitle != nil {
		p.renderTitle(name)
	}
}

// editLocalTunnel opens the profile editor for this PC's tunnel.
func (p *kaskadPage) editLocalTunnel() {
	tunnel := p.local
	key := p.mainTunnelKey()
	if tunnel == nil || key == "" || !IsAdmin || p.busy || p.localBusy {
		return
	}
	config := runEditDialog(p.Form(), tunnel)
	if config == nil {
		return
	}
	panel := p.panelMode()
	p.run(func() (func(), error) {
		saved, _, err := tunnel.ReplaceConfig(key, config)
		updated := *tunnel
		if saved && !strings.EqualFold(config.Name, tunnel.Name) {
			updated.Name = config.Name
		}
		state, stateErr := updated.State()
		return func() {
			p.local = &updated
			if saved {
				if panel {
					p.settings.OwnTunnelName = updated.Name
				} else {
					p.settings.MainTunnelName = updated.Name
					p.settings.MainTunnelKey = config.Interface.PrivateKey.Public().String()
				}
				if saveErr := p.settings.Save(); saveErr != nil {
					p.showError(saveErr)
				}
				p.loadDashboardDetails()
			}
			if stateErr == nil {
				p.localChanged(&updated, state)
			}
		}, err
	})
}

func (p *kaskadPage) updateControls() {
	in := p.client != nil
	p.server.SetEnabled(!p.busy && !in)
	p.email.SetEnabled(!p.busy && !in)
	p.password.SetEnabled(!p.busy && !in)
	p.login.SetEnabled(!p.busy && !in && p.storageOK)
	p.logout.SetEnabled(!p.busy && in)
	p.refresh.SetEnabled(!p.busy && in)
	p.provision.SetEnabled(!p.busy && in)
	if p.deviceList != nil {
		p.deviceList.SetEnabled(!p.busy && in)
	}
	if p.deviceAdd != nil {
		p.deviceAdd.SetEnabled(!p.busy && in)
	}
	if p.deviceRefresh != nil {
		p.deviceRefresh.SetEnabled(!p.busy && in)
	}
	p.appsBlock.refreshControls()
	selected := in && !p.busy && p.selected().ID > 0
	for _, button := range []*walk.PushButton{p.deviceSave, p.deviceExitsBtn, p.deviceSubnetsBtn, p.deviceTrafficBtn, p.deviceToggle, p.deviceDelete} {
		if button != nil {
			button.SetEnabled(selected)
		}
	}
	p.updateDashboard()
}

// Only one request can be active. Walk controls are accessed on the UI thread.
func (p *kaskadPage) run(work func() (func(), error)) {
	if p.busy {
		return
	}
	p.busy = true
	p.requestRevision++
	p.updateControls()
	go func() {
		done, err := work()
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.busy = false
			if done != nil {
				done()
			}
			p.updateControls()
			if err != nil {
				p.showError(err)
			}
		})
	}()
}

func (p *kaskadPage) showError(err error) {
	var failure *kaskad.HTTPError
	if errors.As(err, &failure) {
		switch {
		case failure.Status == 401 && failure.Path == "/api/login":
			err = errors.New(l18n.Sprintf("Incorrect email or password, or the account is disabled."))
		case failure.Status == 401:
			if saveErr := p.clearSession(); saveErr != nil {
				err = errors.New(l18n.Sprintf("Session expired or revoked. The saved session could not be cleared."))
			} else {
				err = errors.New(l18n.Sprintf("Session expired or revoked. Sign in again."))
			}
		case failure.Status == 429:
			err = errors.New(l18n.Sprintf("Too many attempts. Wait five minutes and try again."))
		case failure.Status == 409 && failure.Path == "/api/me/configs":
			err = errors.New(l18n.Sprintf("The server could not create a configuration. Check your account's configuration limit."))
		case failure.Status == 400 && strings.HasSuffix(failure.Path, "/conf"):
			err = errors.New(l18n.Sprintf("The configuration has no assigned internet access or enabled subnets."))
		case failure.Status == 503 && failure.Path == "/api/me/presets":
			err = errors.New(l18n.Sprintf("The panel's route preset catalogue is not available yet."))
		}
	}
	showErrorCustom(p.Form(), kaskadBrand, kaskadErrorText(err))
}

func kaskadErrorText(err error) string {
	text := err.Error()
	if !kRussian() {
		return text
	}
	return strings.NewReplacer(
		"no routes are selected", "Выберите хотя бы один маршрут или включите полный туннель.",
		"invalid routes for subnet ", "Недопустимые маршруты в подсети ",
		"invalid subnet prefix ", "Недопустимый префикс подсети ",
		fmt.Sprintf("more than %d route prefixes", kaskad.MaxRoutePrefixes),
		fmt.Sprintf("Слишком много маршрутов: не больше %d.", kaskad.MaxRoutePrefixes),
		manager.ErrProfileIdentity.Error(), "Локальный профиль изменился. Сначала обновите данные аккаунта.",
		manager.ErrPanelKeyChanged.Error(), "Нельзя заменить ключ профиля, привязанного к панели.",
		manager.ErrRestartApproval.Error(), "VPN подключился во время редактирования. Примените изменения ещё раз и подтвердите переподключение.",
		manager.ErrTunnelChanging.Error(), "Дождитесь завершения подключения или отключения VPN.",
		manager.ErrServiceStopTimeout.Error(), "Не удалось дождаться остановки службы VPN.",
		manager.ErrAppRoutingActive.Error(), "Отключите VPN, прежде чем менять маршрутизацию приложений.",
		"only one application routing mode may be configured", "Можно выбрать только один режим маршрутизации приложений.",
		"VPN-only apps require the experimental x64 driver", "Для этого режима нужен экспериментальный драйвер x64.",
		"VPN-only apps require a single-peer tunnel with automatic routes", "Для этого режима нужен туннель с одним узлом и автоматической настройкой маршрутов.",
		"VPN-only apps require one tunnel IPv4 address and at most one IPv6 address", "Для этого режима нужен один адрес IPv4 и не более одного адреса IPv6 в туннеле.",
		"VPN-only apps require 0.0.0.0/0 in AllowedIPs and ::/0 if the tunnel has an IPv6 address", "Добавьте 0.0.0.0/0 в AllowedIPs и ::/0, если у туннеля есть адрес IPv6.",
	).Replace(text)
}

// tunnelErrorText localizes tunnel service errors shown outside the Kaskad
// page. The service sends a fixed English string, so the text is matched.
func tunnelErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if !kRussian() {
		return text
	}
	return strings.NewReplacer(
		services.ErrorSplitTunnelConflict.Error(),
		"Раздельный туннель недоступен: установлен драйвер раздельного туннеля другого VPN-клиента. Удалите его и перезагрузите Windows.",
		services.ErrorAppVPNDriver.Error(),
		"Не удалось запустить экспериментальный драйвер режима «Только выбранные приложения через VPN».",
	).Replace(text)
}

func (p *kaskadPage) setAccount(account kaskad.Account, preferred int) {
	p.account = account
	if p.local != nil && p.ownConfig().ID != p.settings.OwnConfig.ID {
		p.local, p.localState, p.exitSummary = nil, manager.TunnelUnknown, ""
	}
	p.syncCabinetProfile()
	if p.deviceList != nil {
		p.updateDevices(preferred)
	}
	if p.client != nil && p.status != nil {
		p.status.SetText("")
	}
}

func (p *kaskadPage) signIn() {
	client, err := kaskad.New(p.server.Text(), "")
	if err != nil {
		p.showError(err)
		return
	}
	email, password := strings.TrimSpace(p.email.Text()), p.password.Text()
	if email == "" || password == "" {
		p.showError(errors.New(l18n.Sprintf("Enter your email and password.")))
		return
	}
	p.password.SetText("")
	settings := p.settings
	p.run(func() (func(), error) {
		session, err := client.Login(p.ctx, email, password)
		if err != nil {
			return nil, err
		}
		authenticated, err := kaskad.New(client.Server(), session.Token)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(settings.Server, client.Server()) || settings.Email != session.Email {
			settings.OwnConfig = kaskad.Config{}
			settings.OwnTunnelName, settings.OwnTunnelKey = "", ""
			settings.RouteConfigID, settings.RouteOriginalIP = 0, nil
			settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = 0, nil
			settings.RouteSelection = kaskad.RouteSelection{}
		}
		settings.Server, settings.Email = client.Server(), session.Email
		settings.Token, settings.ExpiresAt = session.Token, session.ExpiresAt
		saveErr := settings.Save()
		catalog, etag := loadOwnRouteCatalog(settings)
		return func() {
			p.client, p.settings = authenticated, settings
			p.routeCatalog, p.routeETag = catalog, etag
			p.setAccount(session.Account, 0)
			if saveErr == nil {
				p.prepareDevice(session.Account, IsAdmin)
			}
		}, saveErr
	})
}

// scheduleAccountRetry retries the failed automatic refresh every 15 seconds
// until it succeeds or the page goes away.
func (p *kaskadPage) scheduleAccountRetry() {
	if p.retryPending {
		return
	}
	p.retryPending = true
	time.AfterFunc(15*time.Second, func() {
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			p.retryPending = false
			if p.ctx.Err() != nil || p.client == nil || !p.panelMode() {
				return
			}
			if p.busy || p.localBusy || !win.IsWindowEnabled(p.Form().Handle()) {
				p.scheduleAccountRetry()
				return
			}
			p.refreshAccountQuiet()
		})
	})
}

func (p *kaskadPage) clearSession() error {
	p.settings.Token, p.settings.ExpiresAt = "", 0
	p.client = nil
	p.updatePanelContext()
	p.routeCatalog, p.routeETag, p.routeIcons = kaskad.PresetCatalog{}, "", nil
	p.local, p.localState, p.exitSummary = nil, manager.TunnelUnknown, ""
	p.setAccount(kaskad.Account{}, 0)
	p.status.SetText(ktext("Sign in with your panel account.", "Войдите с аккаунтом панели."))
	p.updateControls()
	return p.settings.Save()
}

func (p *kaskadPage) signOut() {
	if !p.confirm(ktext("Sign out of the panel? This does not disconnect the VPN.", "Выйти из аккаунта? VPN при этом не отключится.")) {
		return
	}
	client := p.client
	p.run(func() (func(), error) {
		err := client.Logout(p.ctx)
		var failure *kaskad.HTTPError
		if errors.As(err, &failure) && failure.Status == 401 {
			err = nil // The server has already invalidated the token.
		}
		return func() {
			if saveErr := p.clearSession(); saveErr != nil {
				p.showError(saveErr)
			}
		}, err
	})
}

func (p *kaskadPage) refreshAccount() {
	p.refreshAccountWith(false)
}

// refreshAccountQuiet runs the automatic refresh after start-up, when the
// network may not be ready yet: a transport error only updates the status and
// schedules a retry instead of showing a modal dialog.
func (p *kaskadPage) refreshAccountQuiet() {
	p.refreshAccountWith(true)
}

func (p *kaskadPage) refreshAccountWith(quiet bool) {
	client, id := p.client, p.selected().ID
	if client == nil || !p.panelMode() {
		return
	}
	fallback := p.account
	settings := p.settings
	p.run(func() (func(), error) {
		account, err := client.Me(p.ctx)
		if err != nil {
			refreshErr := err
			cfg := ownConfigFor(fallback, settings.DeviceID, settings.OwnConfig.ID)
			local, _, _ := p.resolveDevice(nil, cfg, settings)
			state := localTunnelState(local)
			var httpErr *kaskad.HTTPError
			retry := quiet && !errors.As(err, &httpErr)
			if retry {
				err = nil
			}
			return func() {
				p.local, p.localState, p.exitSummary = local, state, ""
				p.cabinet.exits.setRows(nil, refreshErr)
				p.cabinet.subnets.setRows(nil, refreshErr)
				p.refreshOwnRouteIcons(false)
				if retry {
					p.status.SetText(ktext("The panel is unreachable. Retrying…", "Панель недоступна. Повторяю попытку…"))
					p.scheduleAccountRetry()
				}
			}, err
		}
		cfg := ownConfigFor(account, settings.DeviceID, settings.OwnConfig.ID)
		local, key, lookupErr := p.resolveDevice(client, cfg, settings)
		rememberDevice(&settings, cfg, local, key)
		state := localTunnelState(local)
		rows, exitErr := p.readOwnExits(client, cfg.ID)
		saveErr := settings.Save()
		var httpErr *kaskad.HTTPError
		retry := quiet && lookupErr != nil && !errors.As(lookupErr, &httpErr)
		if !quiet {
			saveErr = errors.Join(saveErr, lookupErr)
		}
		return func() {
			p.settings = settings
			p.local, p.localState = local, state
			p.setAccount(account, id)
			p.cabinet.exits.setRows(rows, exitErr)
			p.loadDashboardDetails()
			p.refreshOwnRouteIcons(true)
			if retry {
				p.status.SetText(ktext("Couldn't verify the local profile. Retrying…", "Не удалось проверить локальный профиль. Повторяю попытку…"))
				p.scheduleAccountRetry()
			}
		}, saveErr
	})
}

func (p *kaskadPage) setupDevice() {
	if !IsAdmin || p.client == nil || !p.panelMode() {
		return
	}
	p.prepareDevice(p.account, true)
}

func (p *kaskadPage) prepareDevice(account kaskad.Account, provision bool) {
	client, device := p.client, p.settings.DeviceID
	settings := p.settings
	account.Configs = append([]kaskad.Config(nil), account.Configs...)
	p.run(func() (func(), error) {
		cfg := ownConfigFor(account, device, settings.OwnConfig.ID)
		profiles, err := readLocalProfiles()
		if err != nil {
			return nil, err
		}
		var profile *conf.Config
		if cfg.ID == 0 && provision {
			// The device id can be lost after a panel-side change; identify
			// this PC's configuration by the interface key before creating a
			// duplicate.
			cfg, profile, err = profiles.findOwnConfig(p.ctx, client, account)
			if err != nil {
				return nil, err
			}
		}
		if cfg.ID == 0 && provision {
			cfg, err = client.Create(p.ctx, device)
			if err != nil {
				return nil, err
			}
			cfg.DeviceID = device
			account.Configs = append(account.Configs, cfg)
		}
		local, key, err := profiles.resolve(p.ctx, client, cfg, settings, profile, provision)
		rememberDevice(&settings, cfg, local, key)
		state := localTunnelState(local)
		rows, exitErr := p.readOwnExits(client, cfg.ID)
		saveErr := settings.Save()
		return func() {
			p.settings = settings
			p.local, p.localState = local, state
			p.setAccount(account, cfg.ID)
			p.cabinet.exits.setRows(rows, exitErr)
			p.loadDashboardDetails()
			p.refreshOwnRouteIcons(true)
		}, errors.Join(err, saveErr)
	})
}

func ownConfig(account kaskad.Account, device string) kaskad.Config {
	for _, cfg := range account.Configs {
		if device != "" && strings.EqualFold(cfg.DeviceID, device) {
			return cfg
		}
	}
	return kaskad.Config{}
}

func configByID(account kaskad.Account, id int) kaskad.Config {
	if id <= 0 {
		return kaskad.Config{}
	}
	for _, cfg := range account.Configs {
		if cfg.ID == id {
			return cfg
		}
	}
	return kaskad.Config{}
}

// ownConfigFor finds this PC's configuration: by the device id first, then by
// the id stored at the last successful match.
func ownConfigFor(account kaskad.Account, device string, previousID int) kaskad.Config {
	cfg := ownConfig(account, device)
	if cfg.ID == 0 {
		cfg = configByID(account, previousID)
	}
	return cfg
}

// legacyTunnelName is the hash-based name older builds used; it is still
// checked so existing installations keep their tunnel.
func legacyTunnelName(server string, id int) string {
	origin := sha256.Sum256([]byte(strings.ToLower(server)))
	return fmt.Sprintf("Kaskad-%x-%s", origin[:5], strconv.FormatInt(int64(id), 36))
}

type localProfiles struct {
	tunnels []manager.Tunnel
	keys    map[string]string
}

func readLocalProfiles() (localProfiles, error) {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return localProfiles{}, err
	}
	profiles := localProfiles{tunnels: tunnels, keys: make(map[string]string, len(tunnels))}
	for i := range tunnels {
		if key, err := tunnels[i].PublicKey(); err == nil {
			profiles.keys[tunnels[i].Name] = key
		}
	}
	return profiles, nil
}

// Names only break ties between profiles already verified by key.
func (profiles localProfiles) match(key, preferred string) *manager.Tunnel {
	if key == "" {
		return nil
	}
	var match *manager.Tunnel
	for i := range profiles.tunnels {
		tunnel := &profiles.tunnels[i]
		if profiles.keys[tunnel.Name] != key {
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

func downloadPanelProfile(ctx context.Context, client *kaskad.Client, id int) (*conf.Config, error) {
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

func (profiles localProfiles) findOwnConfig(ctx context.Context, client *kaskad.Client, account kaskad.Account) (kaskad.Config, *conf.Config, error) {
	var matched kaskad.Config
	var profile *conf.Config
	if len(profiles.keys) == 0 {
		return matched, nil, nil
	}
	for _, cfg := range account.Configs {
		candidate, err := downloadPanelProfile(ctx, client, cfg.ID)
		if err != nil {
			var failure *kaskad.HTTPError
			if errors.As(err, &failure) && (failure.Status == 400 || failure.Status == 404) {
				continue
			}
			return kaskad.Config{}, nil, err
		}
		if profiles.match(candidate.Interface.PrivateKey.Public().String(), "") != nil {
			if matched.ID != 0 {
				return kaskad.Config{}, nil, errors.New(ktext("More than one panel configuration matches a local profile.", "Несколько конфигураций панели совпадают с локальными профилями."))
			}
			matched, profile = cfg, candidate
		}
	}
	return matched, profile, nil
}

func (profiles localProfiles) resolve(ctx context.Context, client *kaskad.Client, cfg kaskad.Config, settings kaskad.Settings, downloaded *conf.Config, provision bool) (*manager.Tunnel, string, error) {
	if cfg.ID <= 0 {
		return nil, "", nil
	}
	key, hint := "", ""
	if cfg.ID == settings.OwnConfig.ID {
		key, hint = settings.OwnTunnelKey, settings.OwnTunnelName
	}
	local := profiles.match(key, hint)
	if local != nil || client == nil {
		return local, key, nil
	}
	if downloaded == nil {
		var err error
		downloaded, err = downloadPanelProfile(ctx, client, cfg.ID)
		if err != nil {
			return nil, key, err
		}
	}
	key = downloaded.Interface.PrivateKey.Public().String()
	if hint == "" {
		hint = legacyTunnelName(client.Server(), cfg.ID)
	}
	local = profiles.match(key, hint)
	if local != nil || !provision {
		return local, key, nil
	}
	if i := downloaded.Interface; i.PreUp != "" || i.PostUp != "" || i.PreDown != "" || i.PostDown != "" {
		return nil, key, errors.New(l18n.Sprintf("The downloaded VPN profile contains scripts and was not imported."))
	}
	used := make(map[string]bool, len(profiles.tunnels))
	for _, tunnel := range profiles.tunnels {
		used[strings.ToLower(tunnel.Name)] = true
	}
	name := kaskad.PanelLabel(client.Server())
	if used[strings.ToLower(name)] || !conf.TunnelNameIsValid(name) {
		base := legacyTunnelName(client.Server(), cfg.ID)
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

func (p *kaskadPage) resolveDevice(client *kaskad.Client, cfg kaskad.Config, settings kaskad.Settings) (*manager.Tunnel, string, error) {
	if cfg.ID <= 0 {
		return nil, "", nil
	}
	profiles, err := readLocalProfiles()
	if err != nil {
		return nil, "", err
	}
	return profiles.resolve(p.ctx, client, cfg, settings, nil, false)
}

func localTunnelState(tunnel *manager.Tunnel) manager.TunnelState {
	if tunnel == nil {
		return manager.TunnelUnknown
	}
	state, _ := tunnel.State()
	return state
}

func rememberDevice(settings *kaskad.Settings, cfg kaskad.Config, tunnel *manager.Tunnel, key string) {
	keyChanged := key != "" && settings.OwnTunnelKey != "" && key != settings.OwnTunnelKey
	if settings.OwnConfig.ID != cfg.ID || keyChanged {
		settings.OwnTunnelName, settings.OwnTunnelKey = "", ""
	}
	if cfg.ID != settings.RouteConfigID || keyChanged {
		settings.RouteConfigID, settings.RouteOriginalIP = 0, nil
		settings.RouteSelection = kaskad.RouteSelection{}
	}
	if cfg.ID != settings.SubnetRouteConfigID || keyChanged {
		settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = 0, nil
	}
	settings.OwnConfig = cfg
	if key != "" {
		settings.OwnTunnelKey = key
	}
	if tunnel != nil {
		settings.OwnTunnelName = tunnel.Name
	}
}

func (p *kaskadPage) readOwnExits(client *kaskad.Client, id int) ([]kaskad.Exit, error) {
	if id > 0 && client != nil {
		return client.Exits(p.ctx, id)
	}
	return nil, nil
}

func kaskadCurrentExitLabel(exits []kaskad.Exit) string {
	for _, exit := range exits {
		if exit.StatusFresh && exit.Current != nil && *exit.Current {
			if exit.Country != "" {
				return exit.Name + " · " + exit.Country
			}
			return exit.Name
		}
	}
	return ""
}

func (p *kaskadPage) confirm(text string) bool {
	return walk.MsgBox(p.Form(), kaskadBrand, text, walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) == walk.DlgCmdYes
}

func (p *kaskadPage) toggleConfig() {
	cfg := p.selected()
	if p.confirm(l18n.Sprintf("Change whether %s is enabled on the server? Disabling it interrupts its VPN access.", cfg.Name)) {
		p.changeConfig(cfg.ID, (*kaskad.Client).Toggle)
	}
}

func (p *kaskadPage) deleteConfig() {
	cfg := p.selected()
	if p.confirm(l18n.Sprintf("Permanently delete %s and its keys and traffic history from the server? The local tunnel will not be deleted.", cfg.Name)) {
		p.changeConfig(cfg.ID, (*kaskad.Client).Delete)
	}
}

func (p *kaskadPage) changeConfig(id int, change func(*kaskad.Client, context.Context, int) error) {
	client := p.client
	p.run(func() (func(), error) {
		if err := change(client, p.ctx, id); err != nil {
			return nil, err
		}
		account, err := client.Me(p.ctx)
		if err != nil {
			return func() { p.setAccount(kaskad.Account{Email: p.settings.Email}, 0) }, err
		}
		return func() { p.setAccount(account, id) }, nil
	})
}

func (p *kaskadPage) showTraffic() {
	client, id := p.client, p.selected().ID
	p.run(func() (func(), error) {
		traffic, err := client.Traffic(p.ctx, id)
		if err != nil {
			return nil, err
		}
		var upload, download uint64
		for _, point := range traffic.Points {
			upload += point.RX
			download += point.TX
		}
		return func() {
			text := l18n.Sprintf("Recorded traffic in the last 24 hours:\nUpload: %d bytes\nDownload: %d bytes", upload, download)
			if len(traffic.Points) == 0 {
				text = l18n.Sprintf("No traffic history yet.")
			}
			walk.MsgBox(p.Form(), "Kaskad", text, walk.MsgBoxOK|walk.MsgBoxIconInformation)
		}, nil
	})
}
