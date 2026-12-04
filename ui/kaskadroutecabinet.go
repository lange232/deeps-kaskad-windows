package ui

import (
	"slices"
	"strings"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

type cabinetRouteRow struct {
	name, meta, icon string
	preset           string
	custom           int
}

type kaskadCabinetRoutes struct {
	cabinetSettings
	page         *kaskadPage
	list         *walk.Composite
	rows         []cabinetRouteRow
	toggles      []*walk.PushButton
	key          string
	profileRead  bool
	profileKnown bool
	profileSplit bool
	haveSaved    bool
	saved, draft kaskad.RouteSelection
}

func newKaskadCabinetRoutes(page *kaskadPage, parent walk.Container, b *kaskadUI) *kaskadCabinetRoutes {
	s := &kaskadCabinetRoutes{page: page}
	s.cabinetSettings = newCabinetSettings(parent, b, ktext("ROUTES THROUGH VPN", "МАРШРУТЫ ЧЕРЕЗ VPN"),
		ktext("Use Edit to add presets or custom routes. Changes take effect after Apply.",
			"Добавьте пресеты или свои маршруты через «Изменить». Переключатели сработают после «Применить»."),
		s.applyDraft, page.openOwnRoutes)
	s.list = b.column(s.body, 0, kCard)
	if b.err == nil {
		s.list.Layout().SetSpacing(0)
	}
	return s
}

func (s *kaskadCabinetRoutes) reset() {
	s.key = s.page.settings.OwnTunnelKey
	s.profileRead, s.profileKnown, s.haveSaved = false, false, false
	s.saved, s.draft = kaskad.RouteSelection{}, kaskad.RouteSelection{}
	s.feedback("", kMuted)
}

func copyRouteSelection(selection kaskad.RouteSelection) kaskad.RouteSelection {
	selection.Presets = slices.Clone(selection.Presets)
	slices.Sort(selection.Presets)
	selection.DisabledPresets = slices.Clone(selection.DisabledPresets)
	slices.Sort(selection.DisabledPresets)
	selection.HiddenPresets = slices.Clone(selection.HiddenPresets)
	slices.Sort(selection.HiddenPresets)
	selection.Custom = slices.Clone(selection.Custom)
	return selection
}

func sameRouteSelection(a, b kaskad.RouteSelection) bool {
	return a.Split == b.Split && slices.Equal(a.Presets, b.Presets) && slices.Equal(a.DisabledPresets, b.DisabledPresets) &&
		slices.Equal(a.HiddenPresets, b.HiddenPresets) &&
		slices.EqualFunc(a.Custom, b.Custom, func(x, y kaskad.NamedRoute) bool {
			return x.Name == y.Name && x.Icon == y.Icon && x.Disabled == y.Disabled && x.ShareApps == y.ShareApps && slices.Equal(x.CIDRs, y.CIDRs)
		})
}

func (s *kaskadCabinetRoutes) dirty() bool {
	return s.haveSaved && !sameRouteSelection(s.saved, s.draft)
}

func (s *kaskadCabinetRoutes) editable() bool {
	p := s.page
	return p.client != nil && p.ownConfig().ID > 0 && p.local != nil && p.settings.OwnTunnelKey != "" &&
		IsAdmin && !p.busy && !p.localBusy
}

func (s *kaskadCabinetRoutes) render() {
	p := s.page
	if s.key != p.settings.OwnTunnelKey {
		s.reset()
	}
	edit := s.editable()
	s.configure.SetEnabled(edit)
	unavailable := ktext("The local profile is not set up.", "Локальный профиль не настроен.")
	own := p.ownConfig().ID
	if own <= 0 || p.local == nil {
		s.apply.SetEnabled(false)
		s.showRows(0, 0, unavailable, s.list)
		return
	}
	baseline := kaskad.RouteSelection{Split: s.profileSplit}
	if p.settings.RouteConfigID == own {
		baseline = p.settings.RouteSelection
	} else if !s.profileKnown {
		s.apply.SetEnabled(false)
		if s.profileRead {
			unavailable = ktext("Could not read the local routes.", "Не удалось прочитать локальные маршруты.")
		} else {
			unavailable = ktext("Loading…", "Загрузка…")
		}
		s.showRows(0, 0, unavailable, s.list)
		return
	}
	baseline = copyRouteSelection(baseline)
	if !s.haveSaved || !sameRouteSelection(s.saved, baseline) {
		s.saved, s.draft, s.haveSaved = baseline, copyRouteSelection(baseline), true
		s.feedback("", kMuted)
	}
	rows := []cabinetRouteRow{{
		name: ktext("Full tunnel", "Полный туннель"),
		meta: ktext("Send all traffic through the VPN", "Весь трафик через VPN"),
		icon: "route",
	}}
	presets := p.routeCatalog.Presets
	for _, id := range s.draft.VisiblePresets() {
		name, meta := id, ktext("Preset unavailable", "Пресет недоступен")
		if index := slices.IndexFunc(presets, func(preset kaskad.RoutePreset) bool { return preset.ID == id }); index >= 0 {
			name = rowText(presets[index].Name)
			meta = routePrefixCount(len(presets[index].CIDRs))
		}
		rows = append(rows, cabinetRouteRow{name: name, meta: meta, icon: presetRouteIcon(id, p.routeIcons[id]), preset: id})
	}
	for index, route := range s.draft.Custom {
		meta := strings.Join(route.CIDRs, ", ")
		if route.ShareApps {
			meta = ktext("All apps", "Все приложения") + " · " + meta
		}
		rows = append(rows, cabinetRouteRow{name: rowText(route.Name), meta: meta, icon: route.Icon, custom: index})
	}
	if !slices.Equal(rows, s.rows) || len(s.toggles) != len(rows) {
		s.buildRows(rows)
	}
	for index, button := range s.toggles {
		on := s.enabled(index)
		mode, label := kButtonToggleOff, ktext("Off", "Выкл.")
		if on {
			mode, label = kButtonToggleOn, ktext("On", "Вкл.")
		}
		if !kHighContrast() {
			label = rows[index].name + " — " + label
		}
		button.SetText(label)
		button.SetEnabled(edit && s.canToggle(index))
		styleKaskadButtonMode(button.Parent(), button, mode)
		button.Invalidate()
	}
	s.showRows(len(rows), len(rows)*cabinetRowHeight+4, "", s.list)
	s.apply.SetEnabled(edit && s.dirty())
}

func (s *kaskadCabinetRoutes) buildRows(rows []cabinetRouteRow) {
	s.list.SetSuspended(true)
	defer s.list.SetSuspended(false)
	children := s.list.Children()
	for index := children.Len() - 1; index >= 0; index-- {
		children.At(index).Dispose()
	}
	s.rows, s.toggles = rows, s.toggles[:0]
	b := kaskadUI{}
	for index, item := range rows {
		line := b.frame(s.list, kCard)
		if b.err != nil {
			return
		}
		size := walk.Size{Height: cabinetRowHeight}
		line.SetMinMaxSize(size, size)
		line.SetLayout(newKaskadLayout(kCabinetRouteRow))
		icon, err := walk.NewImageView(line)
		if err != nil {
			return
		}
		icon.SetMode(walk.ImageViewModeShrink)
		if image, ok := routeIconImage(item.icon, 20); ok {
			icon.SetImage(image)
			icon.Disposing().Attach(image.Dispose)
		}
		text := b.frame(line, kCard)
		if b.err != nil {
			return
		}
		text.SetLayout(newKaskadLayout(kCabinetRouteText))
		for index, value := range []string{item.name, item.meta} {
			label, err := walk.NewTextLabelWithStyle(text, win.SS_ENDELLIPSIS|win.SS_NOPREFIX)
			if err != nil {
				return
			}
			label.SetText(value)
			label.SetTextAlignment(walk.AlignHNearVCenter)
			label.SetToolTipText(value)
			color := kText
			if index == 1 {
				color = kMuted
			}
			kLabelColor(label, color)
		}
		toggle := b.button(line, "", false, func() { s.toggle(index) })
		if b.err != nil {
			return
		}
		size = walk.Size{Width: 50, Height: 24}
		toggle.SetMinMaxSize(size, size)
		toggle.SetToolTipText(item.name)
		s.toggles = append(s.toggles, toggle)
	}
}

func (s *kaskadCabinetRoutes) enabled(index int) bool {
	switch {
	case index == 0:
		return !s.draft.Split
	case s.rows[index].preset != "":
		return slices.Contains(s.draft.Presets, s.rows[index].preset)
	default:
		return !s.draft.Custom[s.rows[index].custom].Disabled
	}
}

func (s *kaskadCabinetRoutes) canToggle(index int) bool {
	if index == 0 || s.draft.Split {
		return true
	}
	row := s.rows[index]
	return row.preset == "" && s.draft.Custom[row.custom].ShareApps
}

func (s *kaskadCabinetRoutes) toggle(index int) {
	if !s.editable() || !s.haveSaved || !s.canToggle(index) {
		return
	}
	row := s.rows[index]
	switch {
	case index == 0:
		s.draft.Split = !s.draft.Split
	case row.preset != "":
		s.draft.TogglePreset(row.preset)
		slices.Sort(s.draft.Presets)
		slices.Sort(s.draft.DisabledPresets)
	default:
		s.draft.Custom[row.custom].Disabled = !s.draft.Custom[row.custom].Disabled
	}
	s.feedback("", kMuted)
	s.render()
}

func (s *kaskadCabinetRoutes) applyDraft() {
	if !s.editable() || !s.dirty() {
		return
	}
	p := s.page
	started, err := p.applyRouteSelection(p.Form(), s.draft, p.routeCatalog.Presets, func(restarted bool, err error) {
		s.render()
		if err != nil {
			s.feedback(kaskadErrorText(err), kAccent)
			return
		}
		s.feedback("", kMuted)
	})
	if err != nil {
		s.feedback(kaskadErrorText(err), kAccent)
	} else if started {
		s.progress(ktext("Applying…", "Применяем…"))
	}
}
