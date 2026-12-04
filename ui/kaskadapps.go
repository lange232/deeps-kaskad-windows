package ui

import (
	"path/filepath"
	"strings"

	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
)

const (
	kaskadViewHome = iota
	kaskadViewDevices
)

// kaskadAppsPage keeps application routing on its own menu page. Rows change
// the draft; Apply saves the whole selection to the local profile.
type kaskadAppsPage struct {
	page *kaskadPage
	body *walk.Composite
	note *walk.TextLabel

	routingRow, modeRow *walk.Composite
	routingToggle       *walk.PushButton
	modeToggle          *walk.PushButton

	add, apply *walk.PushButton
	listCard   *walk.Composite
	list       *appList
	empty      *walk.Composite
	emptyLabel *walk.TextLabel

	draft               []string
	off                 map[string]bool
	vpnOnly             bool
	routingOff          bool
	loaded              bool
	saving              bool
	dirty               bool
	key                 string
	savedVPNOnlyRouting bool
	appliedLive         bool
}

func newKaskadAppsPage(p *kaskadPage, parent walk.Container, b *kaskadUI) (*kaskadAppsPage, error) {
	a := &kaskadAppsPage{page: p}
	a.body = b.column(parent, 6, kSurface)
	if b.err != nil {
		return nil, b.err
	}

	title := b.label(a.body, ktext("APPLICATION ROUTING", "МАРШРУТИЗАЦИЯ ПРИЛОЖЕНИЙ"), kMuted, 9)
	if title != nil {
		title.SetMinMaxSize(walk.Size{Height: 18}, walk.Size{Height: 18})
	}
	card := b.cardFrame(a.body)
	if card != nil {
		card.SetMinMaxSize(walk.Size{Height: 132}, walk.Size{Height: 132})
	}
	inner := b.column(card, 14, kCard)
	a.note = b.label(inner, "", kMuted, 0)
	if a.note != nil {
		a.note.SetMinMaxSize(walk.Size{Height: 18}, walk.Size{Height: 18})
	}

	a.routingRow = b.row(inner)
	b.label(a.routingRow, ktext("Enable app routing", "Маршрутизация приложений"), kText, 0)
	walk.NewHSpacer(a.routingRow)
	a.routingToggle = b.button(a.routingRow, "", false, a.toggleRouting)
	a.modeRow = b.row(inner)
	b.label(a.modeRow, ktext("Only selected apps use VPN (experimental)", "Только выбранные приложения через VPN (эксперимент)"), kText, 0)
	walk.NewHSpacer(a.modeRow)
	a.modeToggle = b.button(a.modeRow, "", false, a.toggleMode)
	if b.err == nil {
		a.routingToggle.SetMinMaxSize(walk.Size{Width: 50, Height: 24}, walk.Size{Width: 50, Height: 24})
		a.modeToggle.SetMinMaxSize(walk.Size{Width: 50, Height: 24}, walk.Size{Width: 50, Height: 24})
		for _, row := range []*walk.Composite{a.routingRow, a.modeRow} {
			if row != nil {
				row.SetMinMaxSize(walk.Size{Height: 30}, walk.Size{Height: 30})
			}
		}
	}

	appsTitle := b.label(a.body, ktext("APPLICATIONS", "ПРИЛОЖЕНИЯ"), kMuted, 9)
	if appsTitle != nil {
		appsTitle.SetMinMaxSize(walk.Size{Height: 18}, walk.Size{Height: 18})
	}
	a.listCard = b.cardFrame(a.body)
	holder := b.column(a.listCard, 0, kCard)
	if b.err == nil {
		holder.Layout().SetSpacing(0)
	}
	if b.err == nil {
		a.list, b.err = newAppList(holder, p.homeView, a.editApp, a.toggleApp, a.removeApp)
	}
	if b.err == nil {
		a.list.SetMinMaxSize(walk.Size{Height: 44}, walk.Size{})
	}
	a.empty = b.column(holder, 14, kCard)
	a.emptyLabel = b.label(a.empty, ktext("No applications are selected.", "Приложения не выбраны."), kMuted, 0)

	buttons := b.row(a.body)
	a.add = b.button(buttons, ktext("Add apps…", "Добавить приложения…"), false, a.addApps)
	if a.add != nil {
		a.add.SetMinMaxSize(walk.Size{Width: 170, Height: 30}, walk.Size{Width: 170, Height: 30})
	}
	walk.NewHSpacer(buttons)
	a.apply = b.button(buttons, ktext("Apply", "Применить"), true, a.applyDraft)
	if b.err != nil {
		return nil, b.err
	}
	if buttons != nil {
		buttons.SetMinMaxSize(walk.Size{Height: 30}, walk.Size{Height: 30})
	}
	walk.NewVSpacer(a.body)
	return a, nil
}

func appRowKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func (a *kaskadAppsPage) reset() {
	a.draft = nil
	a.off = nil
	a.vpnOnly = false
	a.routingOff = false
	a.savedVPNOnlyRouting = false
	a.appliedLive = false
	a.loaded = false
	a.dirty = false
	a.key = ""
	a.render()
}

// setConfig loads a saved profile. Unsaved switches are not overwritten.
func (a *kaskadAppsPage) setConfig(cfg conf.Config, key string) {
	if a.dirty && a.key == key {
		return
	}
	apps, vpnOnly := cfg.AppSelection()
	a.draft = append(a.draft[:0], apps...)
	a.off = make(map[string]bool, len(cfg.DisabledApps))
	for _, path := range cfg.DisabledApps {
		a.off[appRowKey(path)] = true
	}
	a.vpnOnly, a.routingOff = vpnOnly, cfg.AppRoutingDisabled
	a.savedVPNOnlyRouting = cfg.VPNOnlyRouting()
	if a.key != key {
		a.appliedLive = false
	}
	a.key, a.loaded, a.dirty = key, true, false
	a.render()
}

func (a *kaskadAppsPage) updateHint() {
	if a.page.localState != manager.TunnelStarted {
		a.appliedLive = false
	}
	canApplyLive := a.savedVPNOnlyRouting && a.vpnOnly && !a.routingOff && a.page.localState == manager.TunnelStarted
	hint := ""
	if canApplyLive {
		hint = ktext("Apply updates the list without reconnecting. Child processes of selected apps may connect directly, and open connections may drop.",
			"«Применить» обновит список без переподключения. Дочерние процессы выбранных приложений могут выйти в интернет напрямую, а открытые соединения — оборваться.")
	}
	a.note.SetToolTipText(hint)
	a.apply.SetToolTipText(hint)
	switch {
	case !a.loaded:
		a.note.SetText(ktext("The local profile is not available.", "Локальный профиль недоступен."))
	case canApplyLive && a.appliedLive && !a.dirty && !a.saving:
		a.note.SetText(ktext("Applied without reconnecting", "Применено без переподключения"))
	case canApplyLive:
		a.note.SetText(ktext("Apply updates the list without reconnecting.", "«Применить» обновит список без переподключения."))
	case a.page.localState == manager.TunnelStarted:
		a.note.SetText(ktext("Changes take effect at the next connection.", "Изменения вступят в силу при следующем подключении."))
	case a.routingOff:
		a.note.SetText(ktext("App routing is off. The list is kept.", "Маршрутизация выключена. Список приложений сохранён."))
	case a.vpnOnly:
		a.note.SetText(ktext("Other apps and system DNS connect directly.", "Остальные приложения и системный DNS идут напрямую."))
	default:
		a.note.SetText(ktext("Listed apps connect directly.", "Приложения из этого списка подключаются напрямую."))
	}
}

func (a *kaskadAppsPage) setToggle(button *walk.PushButton, on bool) {
	mode, text := kButtonToggleOff, ktext("Off", "Выкл.")
	if on {
		mode, text = kButtonToggleOn, ktext("On", "Вкл.")
	}
	button.SetText(text)
	styleKaskadButtonMode(button.Parent(), button, mode)
	button.Invalidate()
}

func (a *kaskadAppsPage) render() {
	if a.body == nil {
		return
	}
	a.setToggle(a.routingToggle, a.loaded && !a.routingOff)
	a.setToggle(a.modeToggle, a.loaded && a.vpnOnly)
	modal := a.vpnOnly || appVPNDriverInstalled()
	a.modeToggle.SetEnabled(modal)
	a.add.SetEnabled(a.loaded && !a.saving && len(a.draft) < conf.MaxExcludedApps)
	a.apply.SetEnabled(a.loaded && a.dirty && !a.saving)
	a.updateHint()
	count := len(a.draft)
	a.listCard.SetVisible(true)
	a.empty.SetVisible(count == 0)
	a.list.SetVisible(count > 0)
	// Keep the list compact on the dashboard: it scrolls beyond six rows.
	height := cabinetEmptyHeight + 2
	if count > 0 {
		height = min(count, 6)*appListRowHeight + 2
		rows := make([]appListRow, count)
		for i, path := range a.draft {
			rows[i] = appListRow{path: path, name: appName(path), on: !a.off[appRowKey(path)]}
		}
		a.list.SetRows(rows)
	}
	a.listCard.SetMinMaxSize(walk.Size{Height: height}, walk.Size{Height: height})
}

func (a *kaskadAppsPage) toggleRouting() {
	if !a.loaded || a.saving {
		return
	}
	a.routingOff = !a.routingOff
	a.dirty = true
	a.render()
}

func (a *kaskadAppsPage) toggleMode() {
	if !a.loaded || a.saving || !(a.vpnOnly || appVPNDriverInstalled()) {
		return
	}
	a.vpnOnly = !a.vpnOnly
	a.dirty = true
	a.render()
}

func (a *kaskadAppsPage) toggleApp(index int) {
	if !a.canEditApps() || index < 0 || index >= len(a.draft) {
		return
	}
	key := appRowKey(a.draft[index])
	if a.off[key] {
		delete(a.off, key)
	} else {
		a.off[key] = true
	}
	a.dirty = true
	rows := make([]appListRow, len(a.draft))
	for i, path := range a.draft {
		rows[i] = appListRow{path: path, name: appName(path), on: !a.off[appRowKey(path)]}
	}
	a.list.SetRows(rows)
	a.refreshControls()
	a.updateHint()
}

func (a *kaskadAppsPage) addApps() {
	if !a.canEditApps() {
		return
	}
	if !a.vpnOnly && !a.routingOff {
		if name := splitTunnelConflict(); name != "" {
			showWarningCustom(a.page.Form(), ktext("Split tunneling is unavailable", "Раздельный туннель недоступен"), splitTunnelConflictText(name))
			return
		}
	}
	chosen, err := pickInstalledApps(a.page.Form(), a.draft)
	if showError(err, a.page.Form()) || chosen == nil {
		return
	}
	a.draft = append(a.draft, chosen...)
	a.dirty = true
	a.render()
}

// editApp opens the per-application settings: executable path and switch.
func (a *kaskadAppsPage) editApp(index int) {
	if !a.canEditApps() || index < 0 || index >= len(a.draft) {
		return
	}
	oldPath := a.draft[index]
	wasOff := a.off[appRowKey(oldPath)]
	used := func(path string) bool {
		key := appRowKey(path)
		if key == appRowKey(oldPath) {
			return false
		}
		for _, item := range a.draft {
			if appRowKey(item) == key {
				return true
			}
		}
		return false
	}
	newPath, enabled, saved, err := editApplication(a.page.Form(), oldPath, !wasOff, used)
	if showError(err, a.page.Form()) || !saved {
		return
	}
	if newPath != oldPath {
		delete(a.off, appRowKey(oldPath))
		a.draft[index] = newPath
	}
	if enabled {
		delete(a.off, appRowKey(newPath))
	} else {
		a.off[appRowKey(newPath)] = true
	}
	a.dirty = true
	a.render()
}

func (a *kaskadAppsPage) removeApp(index int) {
	if !a.canEditApps() || index < 0 || index >= len(a.draft) {
		return
	}
	delete(a.off, appRowKey(a.draft[index]))
	a.draft = append(a.draft[:index], a.draft[index+1:]...)
	a.dirty = true
	a.render()
}

func (a *kaskadAppsPage) canEditApps() bool {
	return a.loaded && !a.saving && !a.page.busy && !a.page.localBusy
}

func (a *kaskadAppsPage) applyDraft() {
	if !a.loaded || a.saving || a.page.busy || a.page.localBusy || !a.dirty {
		return
	}
	tunnel, key := a.page.local, a.page.mainTunnelKey()
	if tunnel == nil || key == "" || !IsAdmin {
		a.note.SetText(ktext("A local profile and administrator access are required.", "Нужны локальный профиль и права администратора."))
		return
	}
	apps := append([]string(nil), a.draft...)
	off := make([]string, 0, len(a.off))
	for _, path := range apps {
		if a.off[appRowKey(path)] {
			off = append(off, path)
		}
	}
	vpnOnly, routingOff := a.vpnOnly, a.routingOff
	a.saving = true
	a.render()
	a.page.run(func() (func(), error) {
		appliedLive, err := tunnel.SetAppSelection(key, apps, off, vpnOnly, routingOff)
		return func() {
			a.saving = false
			if err == nil {
				a.dirty = false
				a.savedVPNOnlyRouting = vpnOnly && !routingOff
				a.appliedLive = appliedLive
			}
			a.render()
			if err == nil {
				a.page.loadDashboardDetails()
			}
		}, err
	})
}

func (a *kaskadAppsPage) refreshControls() {
	if a == nil || a.apply == nil {
		return
	}
	a.add.SetEnabled(a.canEditApps() && len(a.draft) < conf.MaxExcludedApps)
	a.apply.SetEnabled(a.canEditApps() && a.dirty)
}

func editApplication(owner walk.Form, path string, enabled bool, used func(string) bool) (string, bool, bool, error) {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		return path, enabled, false, err
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Application settings", "Настройки приложения"))
	dlg.SetMinMaxSize(walk.Size{Width: 560, Height: 260}, walk.Size{})
	styleKaskadDialog(dlg)
	b := kaskadUI{}
	b.surface(dlg, kBackground)
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 16, HFar: 18, VFar: 16})
	layout.SetSpacing(8)
	dlg.SetLayout(layout)

	nameLabel := b.label(dlg, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), kText, 12)
	if nameLabel != nil {
		nameLabel.SetMinMaxSize(walk.Size{Height: 22}, walk.Size{Height: 22})
	}
	b.label(dlg, ktext("Executable", "Исполняемый файл"), kMuted, 0)
	exeInput := b.input(dlg)
	if exeInput != nil {
		exeInput.SetReadOnly(true)
		exeInput.SetText(path)
	}
	chooseRow := b.row(dlg)
	walk.NewHSpacer(chooseRow)
	choose := b.button(chooseRow, ktext("Choose .exe…", "Выбрать .exe…"), false, func() {})
	if b.err == nil {
		choose.SetMinMaxSize(walk.Size{Width: 150, Height: 30}, walk.Size{Width: 150, Height: 30})
	}
	note := b.label(dlg, "", kAccent, 0)
	enabledRow := b.row(dlg)
	b.label(enabledRow, ktext("Use this application", "Использовать приложение"), kText, 0)
	walk.NewHSpacer(enabledRow)
	toggle := b.button(enabledRow, "", false, func() {})
	if b.err != nil {
		return path, enabled, false, b.err
	}
	toggle.SetMinMaxSize(walk.Size{Width: 50, Height: 24}, walk.Size{Width: 50, Height: 24})
	on := enabled
	updateToggle := func() {
		mode, text := kButtonToggleOff, ktext("Off", "Выкл.")
		if on {
			mode, text = kButtonToggleOn, ktext("On", "Вкл.")
		}
		toggle.SetText(text)
		styleKaskadButtonMode(enabledRow, toggle, mode)
		toggle.Invalidate()
	}
	updateToggle()
	toggle.Clicked().Attach(func() {
		on = !on
		updateToggle()
	})
	chosen := path
	choose.Clicked().Attach(func() {
		picker := walk.FileDialog{
			Title:  ktext("Choose an executable", "Выберите исполняемый файл"),
			Filter: ktext("Windows applications (*.exe)|*.exe", "Приложения Windows (*.exe)|*.exe"),
		}
		ok, err := picker.ShowOpen(dlg)
		if showError(err, dlg) || !ok {
			return
		}
		candidate := filepath.Clean(picker.FilePath)
		switch {
		case !validAppPath(candidate):
			note.SetText(ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске."))
		case used(candidate):
			note.SetText(ktext("This application is already in the list.", "Это приложение уже есть в списке."))
		default:
			chosen = candidate
			exeInput.SetText(chosen)
			nameLabel.SetText(strings.TrimSuffix(filepath.Base(chosen), filepath.Ext(chosen)))
			note.SetText("")
		}
	})

	footer := b.row(dlg)
	walk.NewHSpacer(footer)
	cancel := b.button(footer, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	save := b.button(footer, ktext("Save", "Сохранить"), true, func() {
		if !validAppPath(chosen) {
			note.SetText(ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске."))
			return
		}
		if used(chosen) {
			note.SetText(ktext("This application is already in the list.", "Это приложение уже есть в списке."))
			return
		}
		dlg.Accept()
	})
	if b.err != nil {
		return path, enabled, false, b.err
	}
	dlg.SetDefaultButton(save)
	dlg.SetCancelButton(cancel)
	if dlg.Run() == walk.DlgCmdOK {
		return chosen, on, true, nil
	}
	return path, enabled, false, nil
}

func (a *kaskadAppsPage) SetVisible(visible bool) {
	if a != nil && a.body != nil {
		a.body.SetVisible(visible)
	}
}
