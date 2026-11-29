package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
)

type kaskadCabinet struct {
	ui       *kaskadUI
	client   *kaskad.Client
	configID int
	exits    *kaskadExitList
	subnets  *kaskadSubnets
	apps     *cabinetSection
	routes   *kaskadCabinetRoutes
}

const cabinetRowHeight = 32
const cabinetEmptyHeight = 28

type cabinetSection struct {
	title   string
	action  func()
	heading *walk.TextLabel
	card    *walk.Composite
	list    *walk.Composite
	noteBox *walk.Composite
	note    *walk.TextLabel
	rows    []*walk.PushButton
	height  int
}

type cabinetRow struct {
	name, meta string
}

func (p *kaskadPage) buildCabinet(parent walk.Container, b *kaskadUI) *kaskadCabinet {
	c := &kaskadCabinet{ui: b}
	c.exits = newKaskadExitList(p, parent, b)
	c.subnets = newKaskadSubnets(p, parent, b)
	c.routes = newKaskadCabinetRoutes(p, parent, b)
	c.apps = c.section(parent, b, ktext("APPS OUTSIDE THE VPN", "ПРИЛОЖЕНИЯ МИМО VPN"), p.pickLocalApps)
	return c
}

func (c *kaskadCabinet) section(parent walk.Container, b *kaskadUI, title string, action func()) *cabinetSection {
	s := &cabinetSection{title: title, action: action}
	header := b.row(parent)
	s.heading = b.label(header, title, kMuted, 9)
	if b.err == nil {
		if _, b.err = walk.NewHSpacer(header); b.err == nil {
			change := b.button(header, ktext("Change  ›", "Изменить  ›"), false, s.action)
			if b.err == nil {
				change.SetMinMaxSize(walk.Size{Height: 20}, walk.Size{})
				styleKaskadButtonMode(header, change, kButtonLink)
			}
		}
	}
	s.card = b.cardFrame(parent)
	inner := b.column(s.card, 0, kCard)
	if b.err == nil {
		inner.Layout().SetSpacing(0)
	}
	s.noteBox, s.note = newCabinetPlaceholder(inner, b)
	s.list = b.column(inner, 0, kCard)
	if b.err == nil {
		s.list.Layout().SetSpacing(0)
	}
	return s
}

func newCabinetPlaceholder(parent walk.Container, b *kaskadUI) (*walk.Composite, *walk.TextLabel) {
	box := b.column(parent, 0, kCard)
	if b.err == nil {
		box.Layout().SetMargins(walk.Margins{HNear: 12, VNear: 4, HFar: 12, VFar: 4})
	}
	return box, b.label(box, "", kMuted, 0)
}

type cabinetSettings struct {
	title, hint string
	currentHint string
	heading     *walk.TextLabel
	status      *walk.TextLabel
	apply       *walk.PushButton
	configure   *walk.PushButton
	card, body  *walk.Composite
	emptyBox    *walk.Composite
	empty       *walk.TextLabel
	height      int
}

func newCabinetSettings(parent walk.Container, b *kaskadUI, title, hint string, apply, configure func()) cabinetSettings {
	s := cabinetSettings{title: title, hint: hint}
	header := b.row(parent)
	s.heading = b.label(header, title, kMuted, 9)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(header)
	}
	if configure != nil {
		s.configure = b.button(header, ktext("Edit…", "Изменить…"), false, configure)
		if b.err == nil {
			size := walk.Size{Width: 92, Height: 26}
			s.configure.SetMinMaxSize(size, size)
		}
	}
	s.apply = b.button(header, ktext("Apply", "Применить"), true, apply)
	if b.err == nil {
		size := walk.Size{Width: 104, Height: 26}
		s.apply.SetMinMaxSize(size, size)
		styleKaskadButtonMode(header, s.apply, kButtonSave)
		s.setHint(hint)
	}
	s.status = b.label(parent, "", kMuted, 0)
	if s.status != nil {
		s.status.SetVisible(false)
	}
	s.card = b.cardFrame(parent)
	s.body = b.frame(s.card, kCard)
	if b.err == nil {
		s.body.SetLayout(newKaskadLayout(kContent))
	}
	s.emptyBox, s.empty = newCabinetPlaceholder(s.body, b)
	return s
}

func (s *cabinetSettings) setHint(text string) {
	s.currentHint = text
	s.heading.SetToolTipText(text)
	s.apply.SetToolTipText(text)
}

func (s *cabinetSettings) feedback(text string, color walk.Color) {
	s.apply.SetText(ktext("Apply", "Применить"))
	s.apply.SetToolTipText(s.currentHint)
	s.status.SetText(text)
	kLabelColor(s.status, color)
	s.status.SetVisible(text != "")
}

func (s *cabinetSettings) progress(text string) {
	s.status.SetVisible(false)
	s.apply.SetText(text)
	s.apply.SetToolTipText(text)
}

func (s *cabinetSettings) showRows(count, height int, placeholder string, content walk.Widget) {
	title := s.title
	if count > 0 {
		title = fmt.Sprintf("%s · %d", title, count)
	} else {
		height = cabinetEmptyHeight
		s.empty.SetText(placeholder)
	}
	s.heading.SetText(title)
	s.emptyBox.SetVisible(count == 0)
	content.SetVisible(count > 0)
	if s.height != height {
		s.height = height
		size := walk.Size{Height: height}
		s.card.SetMinMaxSize(size, size)
	}
}

func (p *kaskadPage) syncCabinetProfile() {
	c := p.cabinet
	if c == nil {
		return
	}
	id := p.ownConfig().ID
	if c.client == p.client && c.configID == id {
		return
	}
	c.client, c.configID = p.client, id
	p.exitSummary = ""
	p.detailsRevision++
	loading := c.client != nil && id > 0
	c.exits.reset(loading)
	c.subnets.reset(loading)
	c.routes.reset()
	p.setOwnApps(nil, false)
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
	height := cabinetEmptyHeight
	if len(rows) > 0 {
		height = cabinetRowHeight*len(rows) + 4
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
			size := walk.Size{Height: cabinetRowHeight}
			row.SetMinMaxSize(size, size)
			styleKaskadButtonMode(s.list, row, kButtonCabinetRow)
			hwnd := row.Handle()
			row.Disposing().Attach(func() { delete(kaskadCabinetRowViews, hwnd) })
			s.rows = append(s.rows, row)
		}
	}
	for i, row := range s.rows {
		if i >= len(rows) {
			break
		}
		item := rows[i]
		kaskadCabinetRowViews[row.Handle()] = cabinetRowView{name: item.name, meta: item.meta, last: i == len(rows)-1}
		row.SetText(item.name + "\t" + item.meta)
		row.SetToolTipText(item.meta)
		row.Invalidate()
	}
	title := s.title
	if len(rows) > 0 {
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

func (p *kaskadPage) renderCabinet() {
	c := p.cabinet
	if c == nil || c.ui == nil || c.ui.err != nil {
		return
	}
	p.syncCabinetProfile()
	c.exits.updateControls()
	c.subnets.updateControls()
	p.renderOwnRoutes()
}

func (p *kaskadPage) renderOwnRoutes() {
	if p.cabinet != nil {
		p.cabinet.routes.render()
	}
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
