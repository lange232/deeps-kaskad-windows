package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
)

// The account page follows the mobile cabinet: a summary card with the
// session, then read-only lists of exits, subnets and excluded applications.
type kaskadCabinet struct {
	ui      *kaskadUI
	account *walk.Composite
	server  *walk.TextLabel
	session *walk.TextLabel
	exits   *cabinetSection
	subnets *cabinetSection
	apps    *cabinetSection
	routes  *cabinetSection
}

type cabinetSection struct {
	title     string
	action    func()
	header    *walk.Composite
	heading   *walk.TextLabel
	changeBtn *walk.PushButton
	card      *walk.Composite
	list      *walk.Composite
	noteBox   *walk.Composite
	note      *walk.TextLabel
	rows      []*walk.PushButton
	routeRows []*walk.Composite
	routeSig  string
	data      []cabinetRow
	height    int
	threshold int
}

type cabinetRow struct {
	name, meta, state string
	icon              string
	dot, stateColor   walk.Color
	dotSet            bool
}

func (p *kaskadPage) buildCabinet(parent walk.Container, b *kaskadUI) *kaskadCabinet {
	c := &kaskadCabinet{ui: b}
	c.account = b.cardFrame(parent)
	if b.err == nil {
		c.account.SetMinMaxSize(walk.Size{Height: 54}, walk.Size{Height: 54})
	}
	info := b.column(c.account, 12, kCard)
	c.server = b.label(info, "", kText, 0)
	c.session = b.label(info, "", kMuted, 0)
	if b.err == nil {
		if font, err := walk.NewFont("Consolas", 9, 0); err == nil {
			c.server.SetFont(font)
			c.account.Disposing().Attach(font.Dispose)
		}
	}
	c.exits = c.section(parent, b, ktext("INTERNET EXITS", "ИНТЕРНЕТ-ВЫХОДЫ"), p.openOwnExits, 3)
	c.subnets = c.section(parent, b, ktext("SUBNETS", "ПОДСЕТИ"), p.openOwnSubnets, 0)
	c.apps = c.section(parent, b, ktext("APPS OUTSIDE THE VPN", "ПРИЛОЖЕНИЯ МИМО VPN"), p.pickLocalApps, 0)
	c.routes = c.section(parent, b, ktext("ROUTES THROUGH VPN", "МАРШРУТЫ ЧЕРЕЗ VPN"), p.openOwnRoutes, 0)
	p.renderCabinet()
	return c
}

func (c *kaskadCabinet) section(parent walk.Container, b *kaskadUI, title string, action func(), threshold int) *cabinetSection {
	s := &cabinetSection{title: title, action: action, threshold: threshold}
	s.header = b.row(parent)
	header := s.header
	s.heading = b.label(header, title, kMuted, 9)
	if b.err == nil {
		if _, b.err = walk.NewHSpacer(header); b.err == nil {
			s.changeBtn = b.button(header, ktext("Change  ›", "Изменить  ›"), false, s.action)
			if b.err == nil {
				s.changeBtn.SetMinMaxSize(walk.Size{Height: 20}, walk.Size{})
				styleKaskadButtonMode(header, s.changeBtn, kButtonLink)
			}
		}
	}
	s.card = b.cardFrame(parent)
	inner := b.column(s.card, 0, kCard)
	if b.err == nil {
		inner.Layout().SetSpacing(0)
	}
	s.noteBox = b.column(inner, 16, kCard)
	if b.err == nil {
		s.noteBox.SetMinMaxSize(walk.Size{Height: 54}, walk.Size{Height: 54})
	}
	s.note = b.label(s.noteBox, "", kMuted, 0)
	s.list = b.column(inner, 0, kCard)
	if b.err == nil {
		s.list.Layout().SetSpacing(0)
	}
	return s
}

func (p *kaskadPage) setOwnExits(rows []kaskad.Exit) {
	if p.cabinet == nil || p.cabinet.exits == nil {
		return
	}
	list := make([]cabinetRow, 0, len(rows))
	for _, exit := range rows {
		row := cabinetRow{name: rowText(exit.Name), dot: exitStatusColor(exit), dotSet: true}
		row.meta = strings.TrimSpace(rowText(exit.Country))
		if status := strings.TrimSpace(exitStatusText(exit)); status != "" {
			if row.meta != "" {
				row.meta += " · "
			}
			row.meta += status
		}
		if exit.StatusFresh && exit.Current != nil && *exit.Current {
			row.state, row.stateColor = ktext("Active", "Активный"), kBlue
		} else if exit.Pinned {
			row.state, row.stateColor = ktext("Pinned", "Закреплён"), kBlue
		}
		list = append(list, row)
	}
	p.showSection(p.cabinet.exits, list,
		ktext("No internet exits are granted.", "Интернет-выходы не выданы."),
		ktext("Could not load exits.", "Не удалось загрузить выходы."), true, false)
}

func (p *kaskadPage) setOwnSubnets(rows []kaskad.Subnet, known bool) {
	if p.cabinet == nil || p.cabinet.subnets == nil {
		return
	}
	if !known && len(rows) == 0 {
		p.showSection(p.cabinet.subnets, nil,
			ktext("No subnets are granted.", "Подсети не выданы."),
			ktext("Could not load subnets.", "Не удалось загрузить подсети."), false, false)
		return
	}
	list := make([]cabinetRow, 0, len(rows))
	for _, subnet := range rows {
		row := cabinetRow{name: rowText(subnet.Name), meta: rowText(subnet.Routes), dot: kMuted, dotSet: true}
		if subnet.Enabled {
			row.dot, row.state, row.stateColor = kGreen, ktext("Enabled", "Включено"), kGreen
		} else {
			row.state = ktext("Disabled", "Отключено")
			row.stateColor = kMuted
		}
		list = append(list, row)
	}
	p.showSection(p.cabinet.subnets, list,
		ktext("No subnets are granted.", "Подсети не выданы."),
		ktext("Could not load subnets.", "Не удалось загрузить подсети."), known, false)
}

func (p *kaskadPage) setOwnApps(paths []string, known bool) {
	if p.cabinet == nil || p.cabinet.apps == nil {
		return
	}
	if !known {
		p.showSection(p.cabinet.apps, nil,
			ktext("The local profile is not set up.", "Локальный профиль не настроен."),
			ktext("The local profile is not set up.", "Локальный профиль не настроен."), false, false)
		return
	}
	list := make([]cabinetRow, 0, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		list = append(list, cabinetRow{name: filepath.Base(path), meta: path})
	}
	p.showSection(p.cabinet.apps, list,
		ktext("No applications are outside the VPN.", "Исключённых приложений нет."),
		ktext("Could not read the local profile.", "Не удалось прочитать локальный профиль."), true, false)
}

func (p *kaskadPage) showSection(s *cabinetSection, rows []cabinetRow, empty, failed string, known, fail bool) {
	if s == nil || p.cabinet == nil || p.cabinet.ui == nil || p.cabinet.ui.err != nil {
		return
	}
	s.data = rows
	height := 54
	if len(rows) > 0 {
		height = 40*len(rows) + 2
	}
	if height != s.height {
		s.height = height
		s.card.SetMinMaxSize(walk.Size{Height: height}, walk.Size{Height: height})
		if s.card.Parent() != nil {
			s.card.Parent().RequestLayout()
		}
	}
	if len(s.rows) != len(rows) {
		for _, row := range s.rows {
			row.Dispose()
		}
		s.rows = s.rows[:0]
		for range rows {
			row := p.cabinet.ui.button(s.list, "", false, s.action)
			if row == nil {
				break
			}
			row.SetMinMaxSize(walk.Size{Height: 40}, walk.Size{Height: 40})
			styleKaskadButtonMode(s.list, row, kButtonExitRow)
			hwnd := row.Handle()
			row.Disposing().Attach(func() { delete(kaskadExitRowViews, hwnd) })
			s.rows = append(s.rows, row)
		}
	}
	for i, row := range s.rows {
		if i >= len(rows) {
			break
		}
		item := rows[i]
		view := &kaskadExitRowView{dot: item.dot, dotSet: item.dotSet, state: item.state, stateColor: item.stateColor, last: i == len(rows)-1}
		kaskadExitRowViews[row.Handle()] = view
		row.SetText(item.name + "\t" + item.meta)
		row.Invalidate()
	}
	title := s.title
	showCount := len(rows) > 0
	if s.threshold > 0 {
		showCount = len(rows) > s.threshold
	}
	if showCount {
		title = fmt.Sprintf("%s · %d", title, len(rows))
	}
	s.heading.SetText(title)
	if len(rows) == 0 {
		text, color := ktext("Loading…", "Загрузка…"), kMuted
		switch {
		case fail:
			text, color = failed, kAccent
		case known:
			text, color = empty, kMuted
		}
		s.note.SetText(text)
		kLabelColor(s.note, color)
	}
	s.noteBox.SetVisible(len(rows) == 0)
	s.list.SetVisible(len(rows) > 0)
}

// showRouteRows renders the routes section as plain rows with an icon: the
// section opens its editor through the header action, so the rows do not need
// selection.
func (p *kaskadPage) showRouteRows(rows []cabinetRow, empty string) {
	c := p.cabinet
	if c == nil || c.routes == nil || c.ui == nil || c.ui.err != nil {
		return
	}
	s, ui := c.routes, c.ui
	s.data = rows
	height := 54
	if len(rows) > 0 {
		height = 40*len(rows) + 2
	}
	if height != s.height {
		s.height = height
		s.card.SetMinMaxSize(walk.Size{Height: height}, walk.Size{Height: height})
		if s.card.Parent() != nil {
			s.card.Parent().RequestLayout()
		}
	}
	signature := routeRowsSignature(rows)
	if signature != s.routeSig {
		s.routeSig = signature
		for _, row := range s.routeRows {
			row.Dispose()
		}
		s.routeRows = s.routeRows[:0]
		s.list.SetSuspended(true)
		for _, item := range rows {
			row, err := walk.NewComposite(s.list)
			if err != nil {
				break
			}
			row.SetMinMaxSize(walk.Size{Height: 40}, walk.Size{Height: 40})
			layout := walk.NewHBoxLayout()
			layout.SetMargins(walk.Margins{HNear: 16, VNear: 3, HFar: 16, VFar: 3})
			layout.SetSpacing(10)
			layout.SetAlignment(walk.AlignHNearVCenter)
			row.SetLayout(layout)
			iconView, err := walk.NewImageView(row)
			if err == nil {
				iconView.SetMode(walk.ImageViewModeShrink)
				iconView.SetMinMaxSize(walk.Size{Width: 22, Height: 22}, walk.Size{Width: 22, Height: 22})
				if image, ok := routeIconImage(item.icon, 22); ok {
					iconView.SetImage(image)
					iconView.Disposing().Attach(image.Dispose)
				}
			}
			text, err := walk.NewComposite(row)
			if err != nil {
				break
			}
			column := walk.NewVBoxLayout()
			column.SetMargins(walk.Margins{})
			column.SetSpacing(0)
			column.SetAlignment(walk.AlignHNearVNear)
			text.SetLayout(column)
			ui.label(text, item.name, kText, 0)
			if item.meta != "" {
				ui.label(text, item.meta, kMuted, 0)
			}
			s.routeRows = append(s.routeRows, row)
		}
		s.list.SetSuspended(false)
	}
	title := s.title
	if len(rows) > 0 {
		title = fmt.Sprintf("%s · %d", title, len(rows))
	}
	s.heading.SetText(title)
	if len(rows) == 0 {
		s.note.SetText(empty)
		kLabelColor(s.note, kMuted)
	}
	s.noteBox.SetVisible(len(rows) == 0)
	s.list.SetVisible(len(rows) > 0)
}

// routeRowsSignature lets the cabinet keep its route widgets when the data
// did not change; the dashboard refreshes every few seconds.
func routeRowsSignature(rows []cabinetRow) string {
	var b strings.Builder
	for _, row := range rows {
		b.WriteString(row.icon)
		b.WriteByte(0)
		b.WriteString(row.name)
		b.WriteByte(0)
		b.WriteString(row.meta)
		b.WriteByte(1)
	}
	return b.String()
}

func (p *kaskadPage) failOwnExits() {
	if p.cabinet == nil || p.cabinet.exits == nil || len(p.cabinet.exits.data) > 0 {
		return
	}
	p.showSection(p.cabinet.exits, nil,
		ktext("No internet exits are granted.", "Интернет-выходы не выданы."),
		ktext("Could not load exits.", "Не удалось загрузить выходы."), false, true)
}

func (p *kaskadPage) failOwnSubnets() {
	if p.cabinet == nil || p.cabinet.subnets == nil || len(p.cabinet.subnets.data) > 0 {
		return
	}
	p.showSection(p.cabinet.subnets, nil,
		ktext("No subnets are granted.", "Подсети не выданы."),
		ktext("Could not load subnets.", "Не удалось загрузить подсети."), false, true)
}

func (p *kaskadPage) resetOwnExits() {
	if p.cabinet == nil {
		return
	}
	p.showSection(p.cabinet.exits, nil,
		ktext("No internet exits are granted.", "Интернет-выходы не выданы."),
		ktext("Could not load exits.", "Не удалось загрузить выходы."), false, false)
	p.showSection(p.cabinet.subnets, nil,
		ktext("No subnets are granted.", "Подсети не выданы."),
		ktext("Could not load subnets.", "Не удалось загрузить подсети."), false, false)
	p.showSection(p.cabinet.apps, nil,
		ktext("The local profile is not set up.", "Локальный профиль не настроен."),
		ktext("The local profile is not set up.", "Локальный профиль не настроен."), false, false)
	p.renderOwnRoutes()
}

func (p *kaskadPage) hideCabinet(hidden bool) {
	c := p.cabinet
	if c == nil {
		return
	}
	if c.account != nil {
		c.account.SetVisible(!hidden)
	}
	for _, s := range []*cabinetSection{c.exits, c.subnets, c.apps, c.routes} {
		if s != nil {
			s.header.SetVisible(!hidden)
			s.card.SetVisible(!hidden)
		}
	}
}

func (p *kaskadPage) updateCabinet() {
	p.renderCabinet()
}

func (p *kaskadPage) renderCabinet() {
	c := p.cabinet
	if c == nil || c.ui == nil || c.ui.err != nil || c.server == nil {
		return
	}
	line := strings.TrimSpace(p.settings.Server)
	if email := strings.TrimSpace(p.settings.Email); email != "" {
		if line != "" {
			line += " · "
		}
		line += email
	}
	c.server.SetText(line)
	c.session.SetText(sessionExpiryText(p.settings.ExpiresAt))
	kLabelColor(c.session, sessionExpiryColor(p.settings.ExpiresAt))
	p.renderOwnRoutes()
}

// renderOwnRoutes shows the local split-tunnel choice: the full tunnel or the
// selected presets and custom groups. It never fetches anything.
func (p *kaskadPage) renderOwnRoutes() {
	if p.cabinet == nil || p.cabinet.routes == nil {
		return
	}
	if p.local == nil {
		p.showSection(p.cabinet.routes, nil,
			ktext("The local profile is not set up.", "Локальный профиль не настроен."),
			ktext("The local profile is not set up.", "Локальный профиль не настроен."), false, false)
		return
	}
	selection := p.settings.RouteSelection
	own := ownConfig(p.account, p.settings.DeviceID)
	if p.settings.RouteConfigID != own.ID || !selection.Split {
		p.showRouteRows([]cabinetRow{{
			name: ktext("Full tunnel", "Полный туннель"),
			meta: ktext("All traffic goes through the VPN.", "Весь трафик идёт через VPN."),
			icon: "route",
		}}, ktext("All traffic goes through the VPN.", "Весь трафик идёт через VPN."))
		return
	}
	known := make(map[string]kaskad.RoutePreset, len(p.routeCatalog.Presets))
	for _, preset := range p.routeCatalog.Presets {
		known[preset.ID] = preset
	}
	rows := make([]cabinetRow, 0, len(selection.Presets)+len(selection.Custom))
	for _, id := range selection.Presets {
		name, meta := id, ktext("preset", "пресет")
		if preset, ok := known[id]; ok {
			name = rowText(preset.Name)
			meta = routePrefixCount(len(preset.CIDRs))
		}
		rows = append(rows, cabinetRow{name: name, meta: meta, icon: p.details.routeIcons[id]})
	}
	for _, route := range selection.Custom {
		meta := strings.Join(route.CIDRs, ", ")
		if route.Disabled {
			meta = ktext("off · ", "выкл · ") + meta
		}
		rows = append(rows, cabinetRow{
			name: rowText(route.Name),
			meta: meta,
			icon: route.Icon,
		})
	}
	p.showRouteRows(rows, ktext("No routes are selected.", "Маршруты не выбраны."))
}

func exitStatusColor(row kaskad.Exit) walk.Color {
	switch {
	case !row.StatusFresh || row.Alive == nil:
		return kMuted
	case !*row.Alive:
		return kDown
	case row.Degraded != nil && *row.Degraded:
		return kWarn
	default:
		return kGreen
	}
}

func sessionExpiryText(expiresAt int64) string {
	if expiresAt <= 0 {
		return ktext("Session expiry unknown", "Срок сеанса неизвестен")
	}
	when := time.Unix(expiresAt, 0)
	if time.Until(when) < 72*time.Hour {
		return fmt.Sprintf(ktext("Session expires soon: %s", "Сеанс скоро завершится: %s"), when.Format("02.01.2006 15:04"))
	}
	return fmt.Sprintf(ktext("Session expires: %s", "Сеанс действует до: %s"), when.Format("02.01.2006 15:04"))
}

func sessionExpiryColor(expiresAt int64) walk.Color {
	if expiresAt > 0 && time.Until(time.Unix(expiresAt, 0)) < 72*time.Hour {
		return kAccent
	}
	return kMuted
}
