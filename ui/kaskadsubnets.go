package ui

import (
	"errors"
	"slices"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
)

type kaskadSubnets struct {
	cabinetSettings
	page           *kaskadPage
	list           *walk.Composite
	rows           []*walk.PushButton
	draft          kaskad.SubnetDraft
	loaded, saving bool
	localPending   bool
}

func newKaskadSubnets(page *kaskadPage, parent walk.Container, b *kaskadUI) *kaskadSubnets {
	s := &kaskadSubnets{page: page}
	s.cabinetSettings = newCabinetSettings(parent, b, ktext("SUBNETS", "ПОДСЕТИ"),
		ktext("Apply saves subnets and updates local VPN routes.",
			"«Применить» сохраняет подсети и обновляет локальные маршруты VPN."),
		s.applyDraft, nil)
	s.list = b.column(s.body, 0, kCard)
	if b.err == nil {
		s.list.Layout().SetSpacing(0)
		s.reset(false)
	}
	return s
}

func (s *kaskadSubnets) reset(loading bool) {
	s.draft = kaskad.SubnetDraft{}
	s.loaded, s.saving = false, false
	s.localPending = false
	s.subnetFeedback("", kMuted)
	text := ktext("No subnets are granted.", "Подсети не выданы.")
	if loading {
		text = ktext("Loading…", "Загрузка…")
	}
	s.showRows(0, 0, text, s.list)
	s.renderRows()
}

func (s *kaskadSubnets) setRows(rows []kaskad.Subnet, err error) {
	if s.saving {
		return
	}
	if err != nil {
		if !s.loaded {
			s.showRows(0, 0, ktext("Could not load subnets.", "Не удалось загрузить подсети."), s.list)
		}
		return
	}
	wasDirty := s.draft.Dirty()
	s.draft.Refresh(rows)
	s.loaded = true
	if wasDirty && !s.draft.Dirty() {
		s.subnetFeedback("", kMuted)
	}
	count := len(rows)
	s.showRows(count, count*cabinetRowHeight+4, ktext("No subnets are granted.", "Подсети не выданы."), s.list)
	s.renderRows()
}

func (s *kaskadSubnets) renderRows() {
	count := len(s.draft.Rows)
	b := kaskadUI{}
	if len(s.rows) != count {
		s.list.SetSuspended(true)
		defer s.list.SetSuspended(false)
		for _, row := range s.rows[min(count, len(s.rows)):] {
			row.Dispose()
		}
		s.rows = s.rows[:min(count, len(s.rows))]
		for len(s.rows) < count {
			index := len(s.rows)
			button := b.button(s.list, "", false, func() { s.toggle(index) })
			if b.err != nil {
				break
			}
			size := walk.Size{Height: cabinetRowHeight}
			button.SetMinMaxSize(size, size)
			hwnd := button.Handle()
			button.Disposing().Attach(func() { delete(kaskadCabinetRowViews, hwnd) })
			s.rows = append(s.rows, button)
		}
	}
	for i, button := range s.rows {
		row := s.draft.Rows[i]
		enabled := s.draft.Enabled(row)
		mode := kButtonSubnetOff
		state, color := ktext("Off", "Выключена"), kMuted
		if enabled {
			mode = kButtonSubnetOn
			state, color = ktext("On", "Включена"), kGreen
		}
		if enabled != row.Enabled {
			color = kAccent
			if enabled {
				state = ktext("Will be enabled", "Будет включена")
			} else {
				state = ktext("Will be disabled", "Будет выключена")
			}
		}
		name, routes := rowText(row.Name), rowText(row.Routes)
		kaskadCabinetRowViews[button.Handle()] = cabinetRowView{
			name: name, meta: routes, state: state, stateColor: color, last: i == count-1,
		}
		label := name + " — " + state
		if kHighContrast() && routes != "" {
			label += " · " + routes
		}
		button.SetText(label)
		button.SetToolTipText(routes)
		styleKaskadButtonMode(s.list, button, mode)
		button.Invalidate()
	}
	s.updateControls()
}

func (s *kaskadSubnets) toggle(index int) {
	if !s.loaded || s.saving || index >= len(s.draft.Rows) {
		return
	}
	s.draft.Toggle(s.draft.Rows[index])
	s.subnetFeedback("", kMuted)
	s.renderRows()
}

func (s *kaskadSubnets) subnetFeedback(text string, color walk.Color) {
	if text == "" {
		s.setHint(s.hint)
	}
	s.feedback(text, color)
}

func (s *kaskadSubnets) updateControls() {
	s.apply.SetEnabled(s.loaded && (s.draft.Dirty() || s.localPending) && !s.saving && !s.page.busy && !s.page.localBusy)
	for _, row := range s.rows {
		row.SetEnabled(!s.saving)
	}
}

func (s *kaskadSubnets) applyDraft() {
	p := s.page
	client, id := p.client, p.ownConfig().ID
	if client == nil || id <= 0 || p.busy || p.localBusy || !s.loaded || (!s.draft.Dirty() && !s.localPending) || s.saving {
		return
	}
	tunnel, key := p.local, p.settings.OwnTunnelKey
	if tunnel == nil || key == "" || !IsAdmin {
		s.subnetFeedback(ktext("A local profile and administrator access are required.", "Нужны локальный профиль и права администратора."), kAccent)
		return
	}
	desired, err := kaskad.SubnetPrefixes(s.draft.SelectedRows())
	if err != nil {
		s.subnetFeedback(kaskadErrorText(err), kAccent)
		return
	}
	current, err := tunnel.StoredConfig()
	if err != nil || len(current.Peers) != 1 {
		s.subnetFeedback(ktext("Could not read the local profile.", "Не удалось прочитать локальный профиль."), kAccent)
		return
	}
	required := serverRoutes(current, p.ownConfig().Gateway)
	if p.settings.RouteConfigID == id && p.settings.RouteSelection.Split {
		selected, selectErr := p.settings.RouteSelection.AllowedIPs(p.routeCatalog.Presets)
		if selectErr != nil && !errors.Is(selectErr, kaskad.ErrNoRoutes) {
			s.subnetFeedback(kaskadErrorText(selectErr), kAccent)
			return
		}
		required = append(required, selected...)
	}
	var managed []string
	if p.settings.SubnetRouteConfigID == id {
		managed = p.settings.SubnetManagedRoutes
	}
	before := localAllowedRoutes(current)
	routes, owned, err := kaskad.ReconcileSubnetRoutes(before, managed, required, desired)
	if err != nil {
		s.subnetFeedback(kaskadErrorText(err), kAccent)
		return
	}
	normalizedSubnets, err := conf.NormalizeSharedSubnets(desired)
	if err != nil {
		s.subnetFeedback(kaskadErrorText(err), kAccent)
		return
	}
	currentSubnets, err := conf.NormalizeSharedSubnets(current.SharedSubnets)
	if err != nil {
		s.subnetFeedback(kaskadErrorText(err), kAccent)
		return
	}
	changed := !slices.Equal(before, routes) || !slices.Equal(currentSubnets, normalizedSubnets)
	state, err := tunnel.State()
	if err != nil {
		s.subnetFeedback(kaskadErrorText(err), kAccent)
		return
	}
	restart := changed && state == manager.TunnelStarted
	if restart && !p.confirm(ktext("The VPN will reconnect and current connections will drop. Continue?",
		"VPN будет переподключён, текущие соединения оборвутся. Продолжить?")) {
		return
	}
	if p.busy || p.localBusy || p.client != client || p.local != tunnel || p.settings.OwnTunnelKey != key || p.ownConfig().ID != id {
		return
	}
	s.saving = true
	p.detailsRevision++
	s.progress(ktext("Saving…", "Сохраняем…"))
	ids := s.draft.IDs()
	serverDirty := s.draft.Dirty()
	p.run(func() (func(), error) {
		var serverErr, localErr error
		var saved, restarted bool
		if serverDirty {
			serverErr = client.SetSubnets(p.ctx, id, ids)
		}
		if serverErr == nil && changed {
			saved, restarted, localErr = tunnel.ApplyRoutesAndSubnets(key, routes, normalizedSubnets, restart)
			if restarted {
				localErr = errors.Join(localErr, waitForTunnelStart(p.ctx, tunnel))
			}
		}
		return func() {
			if p.client != client || p.ownConfig().ID != id || p.settings.OwnTunnelKey != key {
				return
			}
			s.saving = false
			if serverErr != nil {
				s.subnetFeedback(cabinetSaveError(serverErr), kAccent)
				return
			}
			s.draft.Commit()
			s.localPending = localErr != nil && !saved
			if saved || !changed {
				settings := p.settings
				settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = id, owned
				if saveErr := settings.Save(); saveErr != nil {
					s.localPending = true
					localErr = errors.Join(localErr, saveErr)
				} else {
					p.settings = settings
				}
			}
			if localErr != nil {
				s.subnetFeedback(ktext("Subnets saved on the server, but local routes were not fully applied. Retry.",
					"Подсети сохранены на сервере, но локальные маршруты применены не полностью. Повторите."), kAccent)
			} else {
				s.subnetFeedback("", kMuted)
			}
			s.renderRows()
			p.loadDashboardDetails()
		}, nil
	})
}
