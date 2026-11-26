package ui

import (
	"fmt"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
)

// The account page follows the mobile cabinet: a summary card with the
// session, then a read-only list of the exits granted to this PC. The page
// shows at most cabinetExitRows rows so it always fits the minimum window
// height; the full list stays in the exit editor.
const cabinetExitRows = 3

type kaskadCabinet struct {
	ui      *kaskadUI
	account *walk.Composite
	server  *walk.TextLabel
	session *walk.TextLabel
	heading *walk.TextLabel
	change  *walk.PushButton
	card    *walk.Composite
	list    *walk.Composite
	noteBox *walk.Composite
	note    *walk.TextLabel
	rows    []*walk.PushButton
	exits   []kaskad.Exit
	height  int
	known   bool
	failed  bool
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

	header := b.row(parent)
	c.heading = b.label(header, ktext("INTERNET EXITS", "ИНТЕРНЕТ-ВЫХОДЫ"), kMuted, 9)
	if b.err == nil {
		if _, b.err = walk.NewHSpacer(header); b.err == nil {
			c.change = b.button(header, ktext("Change  ›", "Изменить  ›"), false, p.openOwnExits)
		}
		if b.err == nil {
			c.change.SetMinMaxSize(walk.Size{Height: 20}, walk.Size{})
			styleKaskadButtonMode(header, c.change, kButtonLink)
		}
	}

	card := b.cardFrame(parent)
	c.card = card
	inner := b.column(card, 0, kCard)
	if b.err == nil {
		inner.Layout().SetSpacing(0)
	}
	c.noteBox = b.column(inner, 16, kCard)
	if b.err == nil {
		c.noteBox.SetMinMaxSize(walk.Size{Height: 54}, walk.Size{Height: 54})
	}
	c.note = b.label(c.noteBox, "", kMuted, 0)
	c.list = b.column(inner, 0, kCard)
	if b.err == nil {
		c.list.Layout().SetSpacing(0)
	}
	p.renderCabinet()
	return c
}

func (p *kaskadPage) setOwnExits(rows []kaskad.Exit) {
	if p.cabinet == nil {
		return
	}
	p.cabinet.exits, p.cabinet.known, p.cabinet.failed = rows, true, false
	p.renderCabinet()
}

func (p *kaskadPage) failOwnExits() {
	if p.cabinet == nil || len(p.cabinet.exits) > 0 {
		return
	}
	p.cabinet.failed = true
	p.renderCabinet()
}

func (p *kaskadPage) resetOwnExits() {
	if p.cabinet == nil {
		return
	}
	p.cabinet.exits, p.cabinet.known, p.cabinet.failed = nil, false, false
	p.renderCabinet()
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

	shown := c.exits
	if len(shown) > cabinetExitRows {
		shown = shown[:cabinetExitRows]
	}
	height := 54
	if len(shown) > 0 {
		height = 40*len(shown) + 2
	}
	if height != c.height {
		c.height = height
		c.card.SetMinMaxSize(walk.Size{Height: height}, walk.Size{Height: height})
		c.card.Parent().RequestLayout()
	}

	if len(c.rows) != len(shown) {
		for _, row := range c.rows {
			row.Dispose()
		}
		c.rows = c.rows[:0]
		for range shown {
			row := c.ui.button(c.list, "", false, p.openOwnExits)
			if row == nil {
				break
			}
			row.SetMinMaxSize(walk.Size{Height: 40}, walk.Size{Height: 40})
			styleKaskadButtonMode(c.list, row, kButtonExitRow)
			hwnd := row.Handle()
			row.Disposing().Attach(func() { delete(kaskadExitRowViews, hwnd) })
			c.rows = append(c.rows, row)
		}
	}
	for i, row := range c.rows {
		if i >= len(shown) {
			break
		}
		exit := shown[i]
		meta := strings.TrimSpace(rowText(exit.Country))
		if status := strings.TrimSpace(exitStatusText(exit)); status != "" {
			if meta != "" {
				meta += " · "
			}
			meta += status
		}
		view := &kaskadExitRowView{dot: exitStatusColor(exit), last: i == len(shown)-1}
		if exit.StatusFresh && exit.Current != nil && *exit.Current {
			view.state, view.stateColor = ktext("Active", "Активный"), kBlue
		} else if exit.Pinned {
			view.state, view.stateColor = ktext("Pinned", "Закреплён"), kBlue
		}
		kaskadExitRowViews[row.Handle()] = view
		row.SetText(rowText(exit.Name) + "\t" + meta)
		row.Invalidate()
	}

	if len(shown) == 0 {
		text, color := ktext("Loading exits…", "Загрузка выходов…"), kMuted
		switch {
		case c.failed:
			text = ktext("Could not load exits.", "Не удалось загрузить выходы.")
			color = kAccent
		case c.known:
			text = ktext("No internet exits are granted.", "Интернет-выходы не выданы.")
		}
		c.note.SetText(text)
		kLabelColor(c.note, color)
	}
	c.noteBox.SetVisible(len(shown) == 0)
	c.list.SetVisible(len(shown) > 0)
	title := ktext("INTERNET EXITS", "ИНТЕРНЕТ-ВЫХОДЫ")
	if len(c.exits) > cabinetExitRows {
		title = fmt.Sprintf("%s · %d", title, len(c.exits))
	}
	c.heading.SetText(title)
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
