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
	"github.com/lxn/walk"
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
	signInBox, devicesBox                        *walk.Composite
	homeBox                                      *walk.Composite
	onDevices                                    bool
	vpnStatus, exitStatus, handshakeStatus       *walk.TextLabel
	homeTitle                                   *walk.TextLabel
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
	local                                        *manager.Tunnel
	localState                                   manager.TunnelState
	configTarget                                 int
	exitSummary                                  string
	renderAccount                                func(string)
	renderTitle                                  func(string)
	titleText                                    string
	retryPending                                 bool
	details                                      dashboardDetails
	detailsRevision                              uint64
	routeCatalog                                 kaskad.PresetCatalog
	routeETag                                    string
	heroCard                                     *walk.Composite
	connectionArea, connectionMenu               *walk.Composite
	homeView                                     *kaskadPageView
	exitEditor                                   *kaskadExitEditor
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
	p.Disposing().Attach(func() { cancel() })
	if err = p.buildDashboard(); err != nil {
		return nil, err
	}
	p.updateControls()
	disposables.Spare()
	return p, nil
}

func (p *kaskadPage) loadSettings() {
	if catalog, etag, err := kaskad.LoadCachedCatalog(); err == nil {
		p.routeCatalog, p.routeETag = catalog, etag
	}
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
			p.status.SetText(ktext("Loading saved session…", "Загрузка сохранённого сеанса…"))
			if cfg := p.settings.OwnConfig; cfg.ID > 0 {
				p.setAccount(kaskad.Account{Email: p.settings.Email, Configs: []kaskad.Config{cfg}}, cfg.ID)
			}
		}
	}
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
	id := p.configTarget
	if id == 0 {
		id = p.selectedDeviceID
	}
	for _, cfg := range p.account.Configs {
		if cfg.ID == id {
			return cfg
		}
	}
	return kaskad.Config{}
}

// localName is the local configuration's tunnel name, shown as the page and
// navigation title.
func (p *kaskadPage) localName() string {
	if p.local != nil {
		return p.local.Name
	}
	return p.settings.OwnTunnelName
}

func (p *kaskadPage) updateTitle() {
	name := p.localName()
	if name == "" {
		name = ktext("This PC", "Этот ПК")
	}
	if name == p.titleText {
		return
	}
	p.titleText = name
	if p.homeTitle != nil {
		p.homeTitle.SetText(name)
	}
	if p.renderTitle != nil {
		p.renderTitle(name)
	}
}

// editLocalTunnel opens the profile editor for this PC's tunnel.
func (p *kaskadPage) editLocalTunnel() {
	tunnel := p.local
	if tunnel == nil || !IsAdmin {
		return
	}
	config := runEditDialog(p.Form(), tunnel)
	if config == nil {
		return
	}
	go func() {
		priorState, _ := tunnel.State()
		_ = tunnel.Delete()
		tunnel.WaitForStop()
		updated, err := manager.IPCClientNewTunnel(config)
		if err != nil {
			p.Synchronize(func() { p.showError(err) })
			return
		}
		if priorState == manager.TunnelStarting || priorState == manager.TunnelStarted {
			_ = updated.Start()
		}
		state, _ := updated.State()
		p.Synchronize(func() {
			p.local = &updated
			p.settings.OwnTunnelName = updated.Name
			_ = p.settings.Save()
			p.localChanged(&updated, state)
			p.updateControls()
		})
	}()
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
	showErrorCustom(p.Form(), kaskadBrand, err.Error())
}

func (p *kaskadPage) setAccount(account kaskad.Account, preferred int) {
	p.account = account
	p.configTarget = 0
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
		settings.Server, settings.Email = client.Server(), session.Email
		settings.Token, settings.ExpiresAt = session.Token, session.ExpiresAt
		settings.OwnConfig = ownConfig(session.Account, settings.DeviceID)
		saveErr := settings.Save()
		return func() {
			p.client, p.settings = authenticated, settings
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
		p.Synchronize(func() {
			p.retryPending = false
			if p.ctx.Err() != nil || p.client == nil || p.busy {
				return
			}
			p.refreshAccountQuiet()
		})
	})
}

func (p *kaskadPage) clearSession() error {
	p.settings.Token, p.settings.ExpiresAt = "", 0
	p.settings.OwnConfig = kaskad.Config{}
	p.settings.OwnTunnelName = ""
	p.client = nil
	p.local, p.localState, p.exitSummary = nil, manager.TunnelUnknown, ""
	p.resetOwnExits()
	p.details = dashboardDetails{}
	if p.exitEditor != nil {
		p.exitEditor.leave(nil)
	}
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
	if client == nil {
		return
	}
	fallback := p.account
	settings := p.settings
	p.run(func() (func(), error) {
		account, err := client.Me(p.ctx)
		if err != nil {
			var httpErr *kaskad.HTTPError
			if quiet && !errors.As(err, &httpErr) {
				cfg := ownConfigFor(fallback, settings.DeviceID, settings.OwnConfig.ID)
				local, state, _, rows, name := p.deviceStatus(client.Server(), nil, cfg, settings.OwnTunnelName)
				return func() {
					p.local, p.localState, p.exitSummary = local, state, ""
					p.setOwnExits(rows)
					if name != "" {
						p.settings.OwnTunnelName = name
					}
					p.status.SetText(ktext("The panel is unreachable. Retrying…", "Панель недоступна. Повторяю попытку…"))
					p.scheduleAccountRetry()
				}, nil
			}
			cfg := ownConfigFor(fallback, settings.DeviceID, settings.OwnConfig.ID)
			local, state, _, rows, name := p.deviceStatus(client.Server(), nil, cfg, settings.OwnTunnelName)
			return func() {
				p.local, p.localState, p.exitSummary = local, state, ""
				p.setOwnExits(rows)
				if name != "" {
					p.settings.OwnTunnelName = name
				}
			}, err
		}
		cfg := ownConfigFor(account, settings.DeviceID, settings.OwnConfig.ID)
		local, state, summary, rows, name := p.deviceStatus(client.Server(), client, cfg, settings.OwnTunnelName)
		settings.OwnConfig = cfg
		settings.OwnTunnelName = name
		saveErr := settings.Save()
		return func() {
			p.settings = settings
			p.local, p.localState, p.exitSummary = local, state, summary
			p.setOwnExits(rows)
			p.setAccount(account, id)
			p.loadDashboardDetails()
		}, saveErr
	})
}

func (p *kaskadPage) setupDevice() {
	if !IsAdmin || p.client == nil {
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
		var err error
		if cfg.ID == 0 && provision {
			// The device id can be lost after a panel-side change; identify
			// this PC's configuration by the interface key before creating a
			// duplicate.
			if found := findOwnConfigByKeys(p.ctx, client, account); found.ID > 0 {
				cfg = found
				account.Configs = append(account.Configs, found)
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
		var local *manager.Tunnel
		state := manager.TunnelUnknown
		ownName := settings.OwnTunnelName
		if cfg.ID > 0 {
			local, ownName, err = findDeviceTunnel(p.ctx, client.Server(), client, cfg, settings.OwnTunnelName)
			if err == nil && local == nil && provision {
				local, err = p.importDevice(client, cfg)
				if err == nil && local != nil {
					ownName = local.Name
				}
			}
			if local != nil {
				state, _ = local.State()
			}
		}
		summary, rows := p.currentExit(client, cfg.ID)
		settings.OwnConfig = cfg
		settings.OwnTunnelName = ownName
		saveErr := settings.Save()
		return func() {
			p.settings = settings
			p.local, p.localState, p.exitSummary = local, state, summary
			p.setOwnExits(rows)
			p.setAccount(account, cfg.ID)
			p.loadDashboardDetails()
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

// findDeviceTunnel locates the local profile of a panel configuration. It
// checks the readable name, the legacy name and the last known name; when the
// user renamed the tunnel, the interface private key identifies it.
func findDeviceTunnel(ctx context.Context, server string, client *kaskad.Client, cfg kaskad.Config, hint string) (*manager.Tunnel, string, error) {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return nil, "", err
	}
	names := []string{kaskad.PanelLabel(server), legacyTunnelName(server, cfg.ID)}
	if hint != "" {
		names = append(names, hint)
	}
	for _, name := range names {
		for i := range tunnels {
			if strings.EqualFold(tunnels[i].Name, name) {
				return &tunnels[i], tunnels[i].Name, nil
			}
		}
	}
	if client == nil {
		return nil, "", nil
	}
	text, err := client.Download(ctx, cfg.ID)
	if err != nil {
		return nil, "", err
	}
	profile, err := conf.FromWgQuick(text, "kaskad-key")
	if err != nil {
		return nil, "", nil
	}
	key := profile.Interface.PrivateKey
	for i := range tunnels {
		local, err := tunnels[i].StoredConfig()
		if err != nil {
			continue
		}
		if local.Interface.PrivateKey == key {
			return &tunnels[i], tunnels[i].Name, nil
		}
	}
	return nil, "", nil
}

// findOwnConfigByKeys identifies this PC's configuration by the interface
// private key when the device id is no longer present on the panel.
func findOwnConfigByKeys(ctx context.Context, client *kaskad.Client, account kaskad.Account) kaskad.Config {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return kaskad.Config{}
	}
	keys := make(map[conf.Key]bool, len(tunnels))
	for i := range tunnels {
		if local, err := tunnels[i].StoredConfig(); err == nil {
			keys[local.Interface.PrivateKey] = true
		}
	}
	if len(keys) == 0 {
		return kaskad.Config{}
	}
	for _, cfg := range account.Configs {
		text, err := client.Download(ctx, cfg.ID)
		if err != nil {
			continue
		}
		profile, err := conf.FromWgQuick(text, "kaskad-key")
		if err != nil {
			continue
		}
		if keys[profile.Interface.PrivateKey] {
			return cfg
		}
	}
	return kaskad.Config{}
}

func (p *kaskadPage) importDevice(client *kaskad.Client, cfg kaskad.Config) (*manager.Tunnel, error) {
	text, err := client.Download(p.ctx, cfg.ID)
	if err != nil {
		return nil, err
	}
	name := kaskad.PanelLabel(client.Server())
	if tunnels, err := manager.IPCClientTunnels(); err == nil {
		for _, tunnel := range tunnels {
			if strings.EqualFold(tunnel.Name, name) {
				name += "-" + strconv.FormatInt(int64(cfg.ID), 36)
				break
			}
		}
	}
	profile, err := conf.FromWgQuick(text, name)
	if err != nil {
		return nil, errors.New(l18n.Sprintf("The panel returned an invalid VPN profile."))
	}
	if i := profile.Interface; i.PreUp != "" || i.PostUp != "" || i.PreDown != "" || i.PostDown != "" {
		return nil, errors.New(l18n.Sprintf("The downloaded VPN profile contains scripts and was not imported."))
	}
	tunnel, err := manager.IPCClientImportNewTunnel(profile)
	if err != nil {
		return nil, err
	}
	return &tunnel, nil
}

func (p *kaskadPage) deviceStatus(server string, client *kaskad.Client, cfg kaskad.Config, hint string) (*manager.Tunnel, manager.TunnelState, string, []kaskad.Exit, string) {
	if cfg.ID == 0 {
		return nil, manager.TunnelUnknown, "", nil, hint
	}
	tunnel, name, err := findDeviceTunnel(p.ctx, server, client, cfg, hint)
	state := manager.TunnelUnknown
	if err == nil && tunnel != nil {
		state, _ = tunnel.State()
	}
	summary, rows := p.currentExit(client, cfg.ID)
	return tunnel, state, summary, rows, name
}

func (p *kaskadPage) currentExit(client *kaskad.Client, id int) (string, []kaskad.Exit) {
	return currentKaskadExit(p.ctx, client, id)
}

func currentKaskadExit(ctx context.Context, client *kaskad.Client, id int) (string, []kaskad.Exit) {
	if id > 0 && client != nil {
		exits, err := client.Exits(ctx, id)
		if err == nil {
			return kaskadCurrentExitLabel(exits), exits
		}
	}
	return "", nil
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
