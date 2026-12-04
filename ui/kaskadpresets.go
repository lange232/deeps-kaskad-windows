package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Route editing is a local choice: the panel serves the preset catalogue but
// routes nothing itself. The selection is written into the local profile's
// AllowedIPs, replacing the default route in split mode.

func allowedStrings(cidrs []conf.IPCidr) []string {
	values := make([]string, 0, len(cidrs))
	for i := range cidrs {
		values = append(values, cidrs[i].String())
	}
	return values
}

func localAllowedRoutes(cfg conf.Config) []string {
	if len(cfg.Peers) != 1 {
		return nil
	}
	return allowedStrings(cfg.Peers[0].AllowedIPs)
}

func localRoutesAreSplit(cfg conf.Config) bool {
	allowed := localAllowedRoutes(cfg)
	return len(allowed) > 0 && !kaskad.RoutesAreFull(allowed)
}

func loadOwnRouteCatalog(settings kaskad.Settings) (kaskad.PresetCatalog, string) {
	var legacySelected []string
	if settings.RouteConfigID > 0 && settings.RouteConfigID == settings.OwnConfig.ID {
		legacySelected = settings.RouteSelection.ConfiguredPresets()
	}
	catalog, etag, _ := kaskad.LoadCachedCatalog(settings.Server, settings.Email, legacySelected)
	return catalog, etag
}

func fetchRouteCatalog(ctx context.Context, client *kaskad.Client, cached kaskad.PresetCatalog, etag string) (kaskad.PresetCatalog, string, bool, error) {
	catalog, newTag, notModified, err := client.Presets(ctx, etag)
	if err != nil || notModified {
		return cached, etag, false, err
	}
	return catalog, newTag, true, nil
}

func (p *kaskadPage) acceptRouteCatalog(client *kaskad.Client, configID int, revision uint64, catalog kaskad.PresetCatalog, etag string, icons map[string]string, fresh bool) bool {
	if p.ctx.Err() != nil || !p.panelMode() || p.client != client || p.routeRevision != revision || p.ownConfig().ID != configID {
		return false
	}
	p.routeCatalog, p.routeETag, p.routeIcons = catalog, etag, icons
	if fresh {
		// Commit the cache on the UI thread in the same order as the updates
		// above, after rejecting superseded requests.
		_ = kaskad.SaveCachedCatalog(client.Server(), p.settings.Email, catalog, etag)
	}
	p.renderOwnRoutes()
	return true
}

func fetchPresetIcons(ctx context.Context, client *kaskad.Client, presets []kaskad.RoutePreset, selectedIDs []string) map[string]string {
	icons := make(map[string]string, len(presets))
	for _, preset := range presets {
		if selectedIDs != nil && !slices.Contains(selectedIDs, preset.ID) {
			continue
		}
		if path, err := client.PresetIconPath(ctx, preset); err == nil && path != "" {
			icons[preset.ID] = path
		}
	}
	return icons
}

func (p *kaskadPage) refreshOwnRouteIcons(refreshCatalog bool) {
	client := p.client
	configID := p.ownConfig().ID
	selectedIDs := p.settings.RouteSelection.ConfiguredPresets()
	if !p.panelMode() || client == nil || configID <= 0 || p.settings.RouteConfigID != configID || len(selectedIDs) == 0 {
		return
	}
	p.routeRevision++
	revision := p.routeRevision
	cached, etag := p.routeCatalog, p.routeETag
	panelCtx := p.panelRequestContext()
	go func() {
		ctx, cancel := context.WithTimeout(panelCtx, 7*time.Second)
		defer cancel()
		catalog, tag := cached, etag
		var fresh bool
		if refreshCatalog {
			catalog, tag, fresh, _ = fetchRouteCatalog(ctx, client, cached, etag)
		} else {
			cancel() // Read cached icons without retrying requests to the offline panel.
		}
		icons := fetchPresetIcons(ctx, client, catalog.Presets, selectedIDs)
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			p.acceptRouteCatalog(client, configID, revision, catalog, tag, icons, fresh)
		})
	}()
}

func (p *kaskadPage) openOwnRoutes() {
	client, cfg := p.client, p.ownConfig()
	if client == nil || cfg.ID <= 0 || !IsAdmin || p.localBusy || p.busy {
		return
	}
	tunnel := p.local
	if tunnel == nil || p.settings.OwnTunnelKey == "" {
		p.showError(errors.New(ktext("The local profile is not set up.", "Локальный профиль не настроен.")))
		return
	}
	cached, etag := p.routeCatalog, p.routeETag
	selection, storedConfigID := p.settings.RouteSelection, p.settings.RouteConfigID
	pending := p.cabinet.routes.dirty()
	if pending {
		selection = p.cabinet.routes.draft
	}
	p.routeRevision++
	revision := p.routeRevision
	p.run(func() (func(), error) {
		catalog, newTag, fresh, fetchErr := fetchRouteCatalog(p.ctx, client, cached, etag)
		iconCtx, cancel := context.WithTimeout(p.ctx, 7*time.Second)
		defer cancel()
		icons := fetchPresetIcons(iconCtx, client, catalog.Presets, nil)
		current, err := tunnel.StoredConfig()
		if err != nil {
			return nil, err
		}
		return func() {
			if !p.acceptRouteCatalog(client, cfg.ID, revision, catalog, newTag, icons, fresh) {
				return
			}
			initial := selection
			if !pending && storedConfigID != cfg.ID {
				initial.Split = localRoutesAreSplit(current)
			}
			required := serverRoutes(current, cfg.Gateway)
			p.showRouteEditor(client, cfg.ID, catalog, icons, fetchErr, initial, required)
		}, nil
	})
}

type routeEditor struct {
	page     *kaskadPage
	client   *kaskad.Client
	configID int
	catalog  kaskad.PresetCatalog
	icons    map[string]string
	required []string
	baseline kaskad.RouteSelection

	full    *walk.CheckBox
	chosen  map[string]bool
	custom  []kaskad.NamedRoute
	scroll  *walk.ScrollView
	list    *customRouteList
	add     *walk.PushButton
	edit    *walk.PushButton
	remove  *walk.PushButton
	summary *walk.TextLabel
	note    *walk.TextLabel
	apply   *walk.PushButton
	saving  bool
}

func (e *routeEditor) selection() kaskad.RouteSelection {
	var visible []string
	for id, checked := range e.chosen {
		if checked {
			visible = append(visible, id)
		}
	}
	selection := e.baseline.WithVisiblePresets(visible)
	selection.Split = !e.full.Checked()
	selection.Custom = append([]kaskad.NamedRoute(nil), e.custom...)
	return selection
}

func (e *routeEditor) showNote(text string) {
	kLabelColor(e.note, kAccent)
	e.note.SetText(text)
}

func (e *routeEditor) refreshSummary() {
	if e.summary == nil {
		return
	}
	if e.full.Checked() {
		e.summary.SetText(ktext("Full tunnel: all traffic goes through the VPN.", "Полный туннель: весь трафик идёт через VPN."))
		return
	}
	selection := e.selection()
	if len(selection.MissingPresets(e.catalog.Presets)) > 0 {
		e.summary.SetText(ktext("Some selected presets are unavailable.", "Некоторые выбранные пресеты недоступны."))
		return
	}
	count := 0
	if routes, err := selection.AllowedIPsWith(e.catalog.Presets, e.required); err == nil {
		count = len(routes)
	} else {
		for _, preset := range e.catalog.Presets {
			if slices.Contains(selection.Presets, preset.ID) {
				count += len(preset.CIDRs)
			}
		}
		for _, route := range e.custom {
			count += len(route.CIDRs)
		}
	}
	e.summary.SetText(ktext("Selected: ", "Выбрано: ") + routePrefixCount(count) + ".")
}

func (e *routeEditor) setMode() {
	enabled := !e.full.Checked()
	if e.scroll != nil {
		e.scroll.SetEnabled(enabled)
	}
	hasRows := len(e.custom) > 0
	if e.edit != nil {
		e.edit.SetEnabled(hasRows)
	}
	if e.remove != nil {
		e.remove.SetEnabled(hasRows)
	}
	if e.note != nil {
		e.note.SetText("")
	}
	e.refreshSummary()
}

func (e *routeEditor) addPresetRow(scroll *walk.ScrollView, preset kaskad.RoutePreset, b kaskadUI) error {
	row, err := walk.NewComposite(scroll)
	if err != nil {
		return err
	}
	layout := walk.NewHBoxLayout()
	layout.SetMargins(walk.Margins{})
	layout.SetSpacing(8)
	layout.SetAlignment(walk.AlignHNearVCenter)
	row.SetLayout(layout)
	view, err := walk.NewImageView(row)
	if err != nil {
		return err
	}
	view.SetMode(walk.ImageViewModeShrink)
	view.SetMinMaxSize(walk.Size{Width: 22, Height: 22}, walk.Size{Width: 22, Height: 22})
	if icon, ok := routeIconImage(presetRouteIcon(preset.ID, e.icons[preset.ID]), 22); ok {
		view.SetImage(icon)
		view.Disposing().Attach(icon.Dispose)
	}
	text, err := walk.NewComposite(row)
	if err != nil {
		return err
	}
	column := walk.NewVBoxLayout()
	column.SetMargins(walk.Margins{})
	column.SetSpacing(1)
	column.SetAlignment(walk.AlignHNearVNear)
	text.SetLayout(column)
	check, err := walk.NewCheckBox(text)
	if err != nil {
		return err
	}
	check.SetText(preset.Name)
	styleKaskadCheckBox(check)
	check.SetChecked(e.chosen[preset.ID])
	check.CheckedChanged().Attach(func() {
		if check.Checked() {
			e.chosen[preset.ID] = true
		} else {
			delete(e.chosen, preset.ID)
		}
		e.note.SetText("")
		e.refreshSummary()
	})
	if preset.Description != "" {
		description := b.label(text, preset.Description, kMuted, 0)
		description.SetMinMaxSize(walk.Size{}, walk.Size{Width: 380})
	}
	if _, err := walk.NewHSpacer(row); err != nil {
		return err
	}
	count := b.label(row, routePrefixCount(len(preset.CIDRs)), kMuted, 0)
	count.SetMinMaxSize(walk.Size{Width: 90}, walk.Size{Width: 90})
	return nil
}

// routePrefixCount pluralises the prefix count for both interface languages.
func routePrefixCount(n int) string {
	if kRussian() {
		switch {
		case n%10 == 1 && n%100 != 11:
			return fmt.Sprintf("%d префикс", n)
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
			return fmt.Sprintf("%d префикса", n)
		default:
			return fmt.Sprintf("%d префиксов", n)
		}
	}
	if n == 1 {
		return "1 prefix"
	}
	return fmt.Sprintf("%d prefixes", n)
}

// serverRoutes are addresses that must stay in the tunnel in split mode: the
// tunnel gateway (the server inside the client network) and the DNS servers.
func serverRoutes(cfg conf.Config, gateway string) []string {
	var routes []string
	if gateway != "" {
		routes = append(routes, gateway+"/32")
	} else {
		for _, address := range cfg.Interface.Addresses {
			if derived := kaskad.TunnelGateway(address.IP.String()); derived != "" {
				routes = append(routes, derived+"/32")
			}
		}
	}
	for _, ip := range cfg.Interface.DNS {
		if ip4 := ip.To4(); ip4 != nil {
			routes = append(routes, net.IP(ip4).String()+"/32")
		}
	}
	return routes
}

func (p *kaskadPage) showRouteEditor(client *kaskad.Client, configID int, catalog kaskad.PresetCatalog, icons map[string]string, fetchErr error, selection kaskad.RouteSelection, required []string) {
	dlg, err := walk.NewDialog(p.Form())
	if err != nil {
		p.showError(err)
		return
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Routes through VPN", "Маршруты через VPN"))
	dlg.SetMinMaxSize(walk.Size{Width: 640, Height: 600}, walk.Size{})
	styleKaskadDialog(dlg)

	e := &routeEditor{
		page: p, client: client, configID: configID, catalog: catalog, icons: icons,
		required: required, baseline: selection, chosen: make(map[string]bool),
		custom: append([]kaskad.NamedRoute(nil), selection.Custom...),
	}
	for _, id := range selection.VisiblePresets() {
		e.chosen[id] = true
	}
	b := kaskadUI{}
	b.surface(dlg, kBackground)
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 16, HFar: 18, VFar: 16})
	layout.SetSpacing(8)
	layout.SetAlignment(walk.AlignHNearVNear)
	dlg.SetLayout(layout)

	e.full, err = walk.NewCheckBox(dlg)
	if err != nil {
		p.showError(err)
		return
	}
	e.full.SetText(ktext("Send all traffic through the VPN (full tunnel)", "Весь трафик через VPN (полный туннель)"))
	styleKaskadCheckBox(e.full)
	e.full.SetChecked(!selection.Split)
	e.full.CheckedChanged().Attach(e.setMode)

	b.label(dlg, ktext("Only the selected prefixes are sent through the VPN. Everything else goes directly.",
		"Через VPN идут только выбранные префиксы. Остальной трафик идёт напрямую."), kMuted, 0)
	catalogNote := b.label(dlg, "", kAccent, 0)
	switch {
	case fetchErr != nil && len(catalog.Presets) == 0:
		catalogNote.SetText(ktext("The preset catalogue is unavailable.", "Каталог пресетов недоступен."))
	case fetchErr != nil:
		catalogNote.SetText(ktext("The catalogue could not be refreshed; showing the cached copy.", "Не удалось обновить каталог; показан сохранённый список."))
	case catalog.Stale:
		catalogNote.SetText(ktext("The panel's preset catalogue is older than a day.", "Каталог пресетов панели старше суток."))
	}
	catalogNote.SetVisible(catalogNote.Text() != "")
	e.note = b.label(dlg, "", kMuted, 0)

	b.label(dlg, ktext("PRESETS", "ПРЕСЕТЫ"), kMuted, 9)
	b.label(dlg, ktext("Checked presets are shown on the main screen. Unchecking hides and disables a preset but keeps it in the profile.",
		"Отмеченные пресеты показываются на главном экране. Снятая отметка скрывает и выключает пресет, но сохраняет его в профиле."), kMuted, 0)
	e.scroll = b.scroll(dlg, kBackground)
	e.scroll.SetMinMaxSize(walk.Size{Height: 210}, walk.Size{Height: 210})
	missing := selection.MissingPresets(catalog.Presets)
	if len(catalog.Presets) == 0 && len(missing) == 0 {
		b.label(e.scroll, ktext("No presets are available.", "Доступных пресетов нет."), kMuted, 0)
	}
	for _, preset := range catalog.Presets {
		if err := e.addPresetRow(e.scroll, preset, b); err != nil {
			p.showError(err)
			return
		}
	}
	for _, id := range missing {
		preset := kaskad.RoutePreset{
			ID: id, Name: id,
			Description: ktext("Unavailable. Clear this selection to apply the other routes.", "Недоступен. Снимите отметку, чтобы применить остальные маршруты."),
		}
		if err := e.addPresetRow(e.scroll, preset, b); err != nil {
			p.showError(err)
			return
		}
	}

	b.label(dlg, ktext("CUSTOM ROUTES", "СВОИ МАРШРУТЫ"), kMuted, 9)
	listRow := b.row(dlg)
	e.list, err = newCustomRouteList(listRow, func() { e.setMode(); e.note.SetText("") })
	if err != nil {
		p.showError(err)
		return
	}
	e.list.onToggle = func() { e.setMode() }
	e.list.SetMinMaxSize(walk.Size{Height: 44}, walk.Size{Height: 44})
	buttons := b.column(listRow, 0, kBackground)
	buttons.SetMinMaxSize(walk.Size{Width: 130}, walk.Size{Width: 130})
	e.add = b.button(buttons, ktext("Add", "Добавить"), false, func() { e.editRoute(-1, dlg) })
	e.edit = b.button(buttons, ktext("Edit", "Изменить"), false, func() { e.editRoute(e.list.CurrentIndex(), dlg) })
	e.remove = b.button(buttons, ktext("Remove", "Удалить"), false, func() { e.removeRoute(e.list.CurrentIndex()) })
	e.list.SetRows(e.custom)

	footer := b.row(dlg)
	e.summary = b.label(footer, "", kMuted, 0)
	if _, err := walk.NewHSpacer(footer); err != nil {
		p.showError(err)
		return
	}
	cancel := b.button(footer, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	e.apply = b.button(footer, ktext("Apply", "Применить"), true, func() { e.applySelection(dlg) })
	if b.err != nil {
		p.showError(b.err)
		return
	}
	dlg.SetCancelButton(cancel)
	dlg.SetDefaultButton(e.apply)
	dlg.Closing().Attach(func(canceled *bool, _ walk.CloseReason) {
		if e.saving {
			*canceled = true
		}
	})
	e.setMode()
	dlg.Run()
}

func (e *routeEditor) editRoute(index int, owner walk.Form) {
	route := kaskad.NamedRoute{Icon: routeIcons[0].ID}
	editing := index >= 0 && index < len(e.custom)
	if editing {
		route = e.custom[index]
	}
	updated, ok := editCustomRoute(owner, route, editing)
	if !ok {
		return
	}
	if editing {
		e.custom[index] = updated
	} else {
		e.custom = append(e.custom, updated)
	}
	e.list.SetRows(e.custom)
	e.list.SetCurrentIndex(min(max(index, 0), len(e.custom)-1))
	e.setMode()
}

func (e *routeEditor) removeRoute(index int) {
	if index < 0 || index >= len(e.custom) {
		return
	}
	e.custom = append(e.custom[:index], e.custom[index+1:]...)
	e.list.SetRows(e.custom)
	if len(e.custom) > 0 {
		e.list.SetCurrentIndex(min(index, len(e.custom)-1))
	}
	e.setMode()
}

func (e *routeEditor) applySelection(dlg *walk.Dialog) {
	if e.saving {
		return
	}
	if e.page.ownConfig().ID != e.configID || e.page.client != e.client {
		e.showNote(ktext("This PC is not set up yet.", "Этот ПК ещё не настроен."))
		return
	}
	started, err := e.page.applyRouteSelection(dlg, e.selection(), e.catalog.Presets, func(restarted bool, err error) {
		e.saving = false
		if err != nil {
			e.apply.SetEnabled(true)
			e.showNote(kaskadErrorText(err))
			return
		}
		dlg.Accept()
	})
	if err != nil {
		e.showNote(kaskadErrorText(err))
	} else if started {
		e.saving = true
		e.apply.SetEnabled(false)
		e.showNote(ktext("Applying…", "Применяем…"))
	}
}

// The editor and dashboard both use the manager to write AllowedIPs once.
// Read the current profile just before applying to keep its gateway and DNS.
func (p *kaskadPage) applyRouteSelection(owner walk.Form, selection kaskad.RouteSelection, presets []kaskad.RoutePreset, complete func(bool, error)) (bool, error) {
	tunnel, key := p.local, p.settings.OwnTunnelKey
	client, cfg := p.client, p.ownConfig()
	if tunnel == nil || key == "" || client == nil || cfg.ID <= 0 {
		return false, manager.ErrProfileIdentity
	}
	if p.busy || p.localBusy {
		return false, manager.ErrTunnelChanging
	}
	localSubnets, err := selection.SharedAppRoutes()
	if err != nil {
		return false, err
	}
	var selected []string
	if selection.Split {
		if missing := selection.MissingPresets(presets); len(missing) > 0 {
			return false, fmt.Errorf(ktext("Clear the unavailable presets before applying: %s", "Отключите недоступные пресеты перед применением: %s"), strings.Join(missing, ", "))
		}
		var err error
		selected, err = selection.AllowedIPs(presets)
		if err != nil && !errors.Is(err, kaskad.ErrNoRoutes) {
			return false, err
		}
	}
	state, err := tunnel.State()
	if err != nil {
		return false, err
	}
	allowRestart := state == manager.TunnelStarted
	if allowRestart && walk.MsgBox(owner, kaskadBrand,
		ktext("The VPN will reconnect and current connections will drop. Continue?", "VPN будет переподключён, текущие соединения оборвутся. Продолжить?"),
		walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
		return false, nil
	}
	if p.busy || p.localBusy || p.local != tunnel || p.settings.OwnTunnelKey != key || p.client != client || p.ownConfig().ID != cfg.ID {
		return false, manager.ErrTunnelChanging
	}
	var storedOriginal []string
	if p.settings.RouteConfigID == cfg.ID {
		storedOriginal = p.settings.RouteOriginalIP
	}
	p.run(func() (func(), error) {
		// Full tunnel restores the original routes and needs no panel data,
		// so it must stay applicable while the panel is unreachable.
		current, err := tunnel.StoredConfig()
		if err != nil {
			return func() { complete(false, err) }, nil
		}
		subnetRoutes := current.SharedSubnets
		if selection.Split {
			subnets, panelErr := client.Subnets(p.ctx, cfg.ID)
			if panelErr == nil {
				subnetRoutes, err = kaskad.SubnetPrefixes(subnets)
				if err != nil {
					return func() { complete(false, err) }, nil
				}
			}
		}
		original := kaskad.OriginalRoutes(storedOriginal, localAllowedRoutes(current))
		if len(original) == 0 {
			original = []string{"0.0.0.0/0"}
		}
		routes := original
		var subnetOwned []string
		if selection.Split {
			required := serverRoutes(current, cfg.Gateway)
			if len(selected) == 0 && len(subnetRoutes) == 0 {
				err = kaskad.ErrNoRoutes
			} else {
				routes, err = kaskad.NormalizeCIDRs(append(selected, required...))
			}
			if err != nil {
				return func() { complete(false, err) }, nil
			}
			routes, subnetOwned, err = kaskad.ReconcileSubnetRoutes(routes, nil, nil, subnetRoutes)
			if err != nil {
				return func() { complete(false, err) }, nil
			}
		}
		if len(localSubnets) > 0 {
			routes, _, err = kaskad.ReconcileSubnetRoutes(routes, nil, nil, localSubnets)
			if err != nil {
				return func() { complete(false, err) }, nil
			}
		}
		saved, restarted, err := tunnel.ApplyRoutes(key, routes, localSubnets, allowRestart)
		if restarted {
			err = errors.Join(err, waitForTunnelStart(p.ctx, tunnel))
		}
		state, stateErr := tunnel.State()
		return func() {
			if p.client != client || p.ownConfig().ID != cfg.ID || p.settings.OwnTunnelKey != key {
				complete(false, manager.ErrProfileIdentity)
				return
			}
			if saved {
				settings := p.settings
				settings.RouteConfigID = cfg.ID
				settings.RouteSelection = selection
				settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = cfg.ID, subnetOwned
				settings.RouteOriginalIP = original
				if saveErr := settings.Save(); saveErr != nil {
					err = errors.Join(err, saveErr)
				} else {
					p.settings = settings
				}
				p.loadDashboardDetails()
			}
			if stateErr == nil {
				p.localChanged(tunnel, state)
			}
			complete(restarted, err)
		}, nil
	})
	return true, nil
}

func waitForTunnelStart(ctx context.Context, tunnel *manager.Tunnel) error {
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := tunnel.State()
		if err != nil {
			return err
		}
		switch state {
		case manager.TunnelStarted:
			return nil
		case manager.TunnelStopped, manager.TunnelStopping:
			return errors.New(ktext("The VPN did not restart. Check the log.", "VPN не переподключился. Проверьте журнал."))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New(ktext("Timed out waiting for the VPN to start.", "Не удалось дождаться запуска VPN."))
		case <-ticker.C:
		}
	}
}

// editCustomRoute asks for a name, an icon and CIDR prefixes.
func editCustomRoute(owner walk.Form, route kaskad.NamedRoute, editing bool) (kaskad.NamedRoute, bool) {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		showError(err, owner)
		return route, false
	}
	defer dlg.Dispose()
	title := ktext("New custom route", "Новый свой маршрут")
	if editing {
		title = ktext("Edit custom route", "Изменить свой маршрут")
	}
	dlg.SetTitle(title)
	dlg.SetMinMaxSize(walk.Size{Width: 560, Height: 420}, walk.Size{})
	styleKaskadDialog(dlg)
	if !kHighContrast() {
		if brush, err := walk.NewSolidColorBrush(kBackground); err == nil {
			dlg.SetBackground(brush)
			dlg.Disposing().Attach(brush.Dispose)
		}
	}
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 16, HFar: 18, VFar: 16})
	layout.SetSpacing(8)
	layout.SetAlignment(walk.AlignHNearVNear)
	dlg.SetLayout(layout)
	b := kaskadUI{}
	b.label(dlg, ktext("Name", "Название"), kMuted, 0)
	name := b.input(dlg)
	if b.err != nil {
		showError(b.err, owner)
		return route, false
	}
	name.SetText(route.Name)
	name.SetCueBanner(ktext("e.g. Home office", "например, Домашний офис"))
	note := b.label(dlg, "", kAccent, 0)
	row := b.row(dlg)
	iconLabel := b.label(row, ktext("Icon", "Иконка"), kMuted, 0)
	iconLabel.SetMinMaxSize(walk.Size{Width: 60}, walk.Size{Width: 60})
	preview, err := walk.NewImageView(row)
	if err != nil {
		showError(err, owner)
		return route, false
	}
	preview.SetMode(walk.ImageViewModeShrink)
	preview.SetMinMaxSize(walk.Size{Width: 24, Height: 24}, walk.Size{Width: 24, Height: 24})
	combo := b.combo(row)
	if b.err != nil {
		showError(b.err, owner)
		return route, false
	}
	chosenIcon := route.Icon
	var previewImage walk.Image
	setPreview := func(icon string) {
		image, ok := routeIconImage(icon, 24)
		if !ok {
			return
		}
		preview.SetImage(image)
		if previewImage != nil {
			previewImage.Dispose()
		}
		previewImage = image
	}
	dlg.Disposing().Attach(func() {
		if previewImage != nil {
			previewImage.Dispose()
			previewImage = nil
		}
	})
	labels := make([]string, len(routeIcons))
	iconIndex := 0
	for i, icon := range routeIcons {
		labels[i] = ktext(icon.EN, icon.RU)
		if icon.ID == chosenIcon {
			iconIndex = i
		}
	}
	combo.SetModel(labels)
	combo.SetCurrentIndex(iconIndex)
	combo.CurrentIndexChanged().Attach(func() {
		if index := combo.CurrentIndex(); index >= 0 && index < len(routeIcons) {
			chosenIcon = routeIcons[index].ID
			setPreview(chosenIcon)
		}
	})
	b.button(row, ktext("From an app…", "Из приложения…"), false, func() {
		picker := walk.FileDialog{
			Title:  ktext("Choose an application icon", "Выберите иконку приложения"),
			Filter: ktext("Windows applications (*.exe)|*.exe", "Приложения Windows (*.exe)|*.exe"),
		}
		selected, err := picker.ShowOpen(dlg)
		if showError(err, dlg) || !selected {
			return
		}
		path := filepath.Clean(picker.FilePath)
		if routeExeIcon(path, 32) == 0 {
			note.SetText(ktext("This file has no icon.", "У этого файла нет иконки."))
			return
		}
		chosenIcon = "exe:" + path
		setPreview(chosenIcon)
		note.SetText("")
	})
	if chosenIcon != "" {
		setPreview(chosenIcon)
	}
	b.label(dlg, ktext("Prefixes: comma, space or newline separated. An AllowedIPs = line can be pasted as is.",
		"Префиксы: через запятую, пробел или с новой строки. Строку AllowedIPs = можно вставить как есть."), kMuted, 0)
	area, err := walk.NewTextEditWithStyle(dlg, win.WS_VSCROLL|win.ES_MULTILINE|win.ES_AUTOVSCROLL)
	if err != nil {
		showError(err, owner)
		return route, false
	}
	area.SetMinMaxSize(walk.Size{Height: 130}, walk.Size{})
	if !kHighContrast() {
		area.SetTextColor(kText)
		if err := func() error {
			brush, err := walk.NewSolidColorBrush(kBackground)
			if err != nil {
				return err
			}
			area.SetBackground(brush)
			area.Disposing().Attach(brush.Dispose)
			return nil
		}(); err != nil {
			showError(err, owner)
			return route, false
		}
	}
	area.SetText(strings.Join(route.CIDRs, "\r\n"))
	share, err := walk.NewCheckBox(dlg)
	if err != nil {
		showError(err, owner)
		return route, false
	}
	share.SetText(ktext("Available to all apps", "Доступен всем приложениям"))
	share.SetChecked(route.ShareApps)
	share.SetToolTipText(ktext("Also route these addresses for unselected apps in app-only VPN mode.",
		"В режиме «Только выбранные приложения» эти адреса пойдут через VPN и для остальных приложений."))
	footer := b.row(dlg)
	if _, err := walk.NewHSpacer(footer); err != nil {
		showError(err, owner)
		return route, false
	}
	cancel := b.button(footer, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	ok := b.button(footer, ktext("OK", "Готово"), true, func() {
		newName := strings.TrimSpace(name.Text())
		if newName == "" {
			note.SetText(ktext("Enter a name.", "Введите название."))
			return
		}
		if len([]rune(newName)) > 48 {
			note.SetText(ktext("The name is too long.", "Слишком длинное название."))
			return
		}
		var values []string
		for _, line := range strings.Split(strings.ReplaceAll(area.Text(), "\r\n", "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				values = append(values, line)
			}
		}
		cidrs, err := kaskad.ParseCIDRList(strings.Join(values, "\n"))
		if err != nil {
			note.SetText(err.Error())
			return
		}
		if len(cidrs) == 0 {
			note.SetText(ktext("Enter at least one prefix.", "Введите хотя бы один префикс."))
			return
		}
		route.Name = newName
		route.Icon = chosenIcon
		route.CIDRs = cidrs
		route.ShareApps = share.Checked()
		dlg.Accept()
	})
	if err := b.err; err != nil {
		showError(err, owner)
		return route, false
	}
	dlg.SetCancelButton(cancel)
	dlg.SetDefaultButton(ok)
	if dlg.Run() != walk.DlgCmdOK {
		return route, false
	}
	return route, true
}

// customRouteList is an owner-drawn list of user route groups: an icon, a
// name and the prefix count.
type customRouteList struct {
	*walk.ListBox
	rows      []kaskad.NamedRoute
	brush     uintptr
	onToggle  func()
	appPicker bool
}

var customRouteLists = make(map[win.HWND]*customRouteList)
var customRouteParentProc, customRouteListProc uintptr

func init() {
	customRouteParentProc = windows.NewCallback(customRouteParent)
	customRouteListProc = windows.NewCallback(customRouteWndProc)
}

// customRouteWndProc toggles a route group when its checkbox is clicked.
func customRouteWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	if msg == win.WM_KEYDOWN && wp == win.VK_SPACE {
		if d := customRouteLists[win.HWND(hwnd)]; d != nil {
			if index := d.CurrentIndex(); index >= 0 && index < len(d.rows) {
				d.rows[index].Disabled = !d.rows[index].Disabled
				d.Invalidate()
				if d.onToggle != nil {
					d.onToggle()
				}
				return 0
			}
		}
	}
	if msg == win.WM_LBUTTONDOWN {
		if d := customRouteLists[win.HWND(hwnd)]; d != nil {
			x := int(int16(lp))
			if x >= 0 && x <= d.IntFrom96DPI(28) {
				result := win.SendMessage(win.HWND(hwnd), win.LB_ITEMFROMPOINT, 0, lp)
				index := int(int32(result) & 0xffff)
				if int32(result)>>16 == 0 && index >= 0 && index < len(d.rows) {
					d.rows[index].Disabled = !d.rows[index].Disabled
					d.Invalidate()
					if d.onToggle != nil {
						d.onToggle()
					}
					return 0
				}
			}
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func newCustomRouteList(parent walk.Container, onSelect func()) (*customRouteList, error) {
	list, err := walk.NewListBoxWithStyle(parent, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS|win.LBS_NOTIFY|win.LBS_NOINTEGRALHEIGHT)
	if err != nil {
		return nil, err
	}
	d := &customRouteList{ListBox: list}
	if kSubclass.Find() != nil {
		list.Dispose()
		return nil, fmt.Errorf("native list controls are unavailable")
	}
	if ok, _, err := kSubclass.Call(uintptr(parent.Handle()), customRouteParentProc, uintptr(list.Handle()), 0); ok == 0 {
		list.Dispose()
		return nil, fmt.Errorf("initialize route list: %w", err)
	}
	customRouteLists[list.Handle()] = d
	if ok, _, err := kSubclass.Call(uintptr(list.Handle()), customRouteListProc, 1, 0); ok == 0 {
		delete(customRouteLists, list.Handle())
		kRemoveSubclass.Call(uintptr(parent.Handle()), customRouteParentProc, uintptr(list.Handle()))
		list.Dispose()
		return nil, fmt.Errorf("initialize route list rows: %w", err)
	}
	if !kHighContrast() {
		d.brush, _, _ = kCreateBrush.Call(uintptr(kCard))
		win.SetWindowTheme(list.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	style := win.GetWindowLong(list.Handle(), win.GWL_STYLE)
	win.SetWindowLong(list.Handle(), win.GWL_STYLE, style&^win.WS_BORDER&^win.WS_HSCROLL)
	win.SetWindowPos(list.Handle(), 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
	list.CurrentIndexChanged().Attach(onSelect)
	list.Disposing().Attach(func() {
		delete(customRouteLists, list.Handle())
		kRemoveSubclass.Call(uintptr(list.Handle()), customRouteListProc, 1)
		kRemoveSubclass.Call(uintptr(parent.Handle()), customRouteParentProc, uintptr(list.Handle()))
		if d.brush != 0 {
			win.DeleteObject(win.HGDIOBJ(d.brush))
		}
	})
	return d, nil
}

func (d *customRouteList) SetRows(rows []kaskad.NamedRoute) {
	d.rows = rows
	items := make([]string, len(rows))
	for i, row := range rows {
		items[i] = row.Name
	}
	d.SetModel(items)
	win.SendMessage(d.Handle(), win.LB_SETITEMHEIGHT, 0, uintptr(d.IntFrom96DPI(36)))
	d.Invalidate()
}

func customRouteParent(hwnd, msg, wp, lp, listID, _ uintptr) uintptr {
	if msg == win.WM_DRAWITEM && lp != 0 {
		dis := (*win.DRAWITEMSTRUCT)(unsafe.Pointer(lp))
		if uintptr(dis.HwndItem) == listID {
			if d := customRouteLists[win.HWND(listID)]; d != nil {
				d.draw(dis)
				return 1
			}
		}
	}
	if msg == win.WM_CTLCOLORLISTBOX && lp == listID && !kHighContrast() {
		if d := customRouteLists[win.HWND(listID)]; d != nil && d.brush != 0 {
			return d.brush
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func (d *customRouteList) draw(dis *win.DRAWITEMSTRUCT) {
	r, dc := dis.RcItem, dis.HDC
	if dis.ItemID < 0 || int(dis.ItemID) >= len(d.rows) {
		kFill(dc, r, kCard)
		return
	}
	row := d.rows[dis.ItemID]
	selected := dis.ItemState&win.ODS_SELECTED != 0
	bg := kCard
	if selected {
		bg = 0x3a3a3a
	}
	if kHighContrast() {
		bg = walk.Color(win.GetSysColor(win.COLOR_WINDOW))
	}
	kFill(dc, r, bg)
	dp := func(n int) int32 { return int32(d.IntFrom96DPI(n)) }
	cy := (r.Top + r.Bottom) / 2
	fg, muted := kText, kMuted
	if kHighContrast() {
		fg, muted = walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT)), walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT))
	}
	if selected && !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left, Right: r.Left + dp(3), Top: r.Top + dp(4), Bottom: r.Bottom - dp(4)}, kAccent)
	}
	if !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left, Right: r.Right, Top: r.Bottom - 1, Bottom: r.Bottom}, kCardStroke)
	}
	box := win.RECT{Left: r.Left + dp(8), Right: r.Left + dp(21), Top: cy - dp(7), Bottom: cy + dp(6)}
	border := kMuted
	if !row.Disabled {
		border = kAccent
	}
	pen, _, _ := kCreatePen.Call(0, 1, uintptr(border))
	oldPen := win.SelectObject(dc, win.HGDIOBJ(pen))
	oldBrush := win.SelectObject(dc, win.GetStockObject(win.HOLLOW_BRUSH))
	win.Rectangle_(dc, box.Left, box.Top, box.Right, box.Bottom)
	win.SelectObject(dc, oldBrush)
	win.SelectObject(dc, oldPen)
	win.DeleteObject(win.HGDIOBJ(pen))
	if !row.Disabled {
		checkPen, _, _ := kCreatePen.Call(0, 2, uintptr(kAccent))
		oldCheck := win.SelectObject(dc, win.HGDIOBJ(checkPen))
		win.MoveToEx(dc, int(box.Left)+3, int(cy), nil)
		win.LineTo(dc, box.Left+5, cy+3)
		win.LineTo(dc, box.Right-3, box.Top+2)
		win.SelectObject(dc, oldCheck)
		win.DeleteObject(win.HGDIOBJ(checkPen))
	}
	if d.appPicker {
		drawPickerAppIcon(dc, strings.TrimPrefix(row.Icon, "exe:"), r.Left+dp(30), cy-dp(9), dp(18))
	} else {
		drawRouteIcon(dc, row.Icon, r.Left+dp(30), cy-dp(9), dp(18))
	}
	font := win.SendMessage(d.Handle(), win.WM_GETFONT, 0, 0)
	if font != 0 {
		old := win.SelectObject(dc, win.HGDIOBJ(font))
		defer win.SelectObject(dc, old)
	}
	win.SetBkMode(dc, win.TRANSPARENT)
	if row.Disabled {
		win.SetTextColor(dc, win.COLORREF(muted))
	} else {
		win.SetTextColor(dc, win.COLORREF(fg))
	}
	name := win.RECT{Left: r.Left + dp(56), Top: r.Top, Right: r.Right - dp(120), Bottom: r.Bottom}
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(row.Name), -1, &name, win.DT_VCENTER|win.DT_SINGLELINE|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	win.SetTextColor(dc, win.COLORREF(muted))
	count := win.RECT{Left: r.Right - dp(130), Top: r.Top, Right: r.Right - dp(12), Bottom: r.Bottom}
	text := routePrefixCount(len(row.CIDRs))
	if row.Disabled {
		text = ktext("off · ", "выкл · ") + text
	}
	if d.appPicker {
		text = ""
		if len(row.CIDRs) > 0 {
			text = row.CIDRs[0]
		}
	}
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(text), -1, &count, win.DT_VCENTER|win.DT_SINGLELINE|win.DT_RIGHT|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
}
