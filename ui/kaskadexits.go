package ui

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

type kaskadExitEditor struct {
	page                       *kaskadPage
	frame                      *walk.Composite
	listCard                   *walk.Composite
	list                       *walk.ListBox
	back, save, discard, stay  *walk.PushButton
	hint, note                 *walk.TextLabel
	client                     *kaskad.Client
	id                         int
	draft                      kaskad.ExitDraft
	loaded, open, saving       bool
	operation                  context.Context
	cancel                     context.CancelFunc
	pending                    func()
	confirming                 bool
	animation                  uint64
	drag, drop, edge, pointerY int
	dpi                        int
	listBrush                  uintptr
}

func newKaskadExitEditor(page *kaskadPage) (*kaskadExitEditor, error) {
	e := &kaskadExitEditor{page: page, drag: -1, drop: -1}
	b := kaskadUI{}
	e.frame = b.frame(page.connectionArea, kSurface)
	if b.err == nil {
		e.frame.SetLayout(newKaskadLayout(kExitEditor))
	}
	header := b.column(e.frame, 0, kSurface)
	headerRow := b.row(header)
	e.back = b.button(headerRow, ktext("‹  Back", "‹  Назад"), false, func() { e.requestLeave(nil) })
	if b.err == nil {
		e.back.SetMinMaxSize(walk.Size{Width: 80, Height: 24}, walk.Size{Width: 80, Height: 24})
		_, b.err = walk.NewHSpacer(headerRow)
	}
	b.label(header, ktext("Internet exits", "Интернет-выходы"), kText, 15)
	e.hint = b.label(header, ktext("Drag to reorder. Click the pin to lock an exit.", "Перетащи выходы. Пин закрепляет один выход."), kMuted, 0)
	e.listCard = b.cardFrame(e.frame)
	if b.err == nil {
		e.list, b.err = walk.NewListBoxWithStyle(e.listCard, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS)
	}
	footer := b.frame(e.frame, kSurface)
	if b.err == nil {
		footer.SetLayout(newKaskadLayout(kExitFooter))
	}
	e.note = b.label(footer, "", kMuted, 0)
	e.stay = b.button(footer, ktext("Stay", "Остаться"), false, func() { e.cancelLeave() })
	e.discard = b.button(footer, ktext("Discard", "Отбросить"), false, func() { e.leave(e.pending) })
	e.save = b.button(footer, ktext("Save", "Сохранить"), true, func() { e.saveDraft() })
	if b.err != nil {
		return nil, b.err
	}
	e.save.SetMinMaxSize(walk.Size{Width: 112, Height: 34}, walk.Size{Width: 112})
	styleKaskadButtonMode(footer, e.save, kButtonSave)
	e.frame.SetVisible(false)
	if err := e.installList(); err != nil {
		return nil, err
	}
	e.update(false)
	return e, nil
}

func (p *kaskadPage) openOwnExits() {
	device := ownConfig(p.account, p.settings.DeviceID)
	if p.client != nil && device.ID > 0 && !p.exitEditor.open {
		p.exitEditor.enter(p.client, device.ID, true)
	}
}

func (e *kaskadExitEditor) enter(client *kaskad.Client, id int, fetch bool) {
	e.client, e.id, e.open = client, id, true
	e.operation, e.cancel = context.WithCancel(e.page.ctx)
	e.loaded, e.saving = false, false
	e.draft = kaskad.ExitDraft{}
	e.note.SetText("")
	e.update(true)
	e.slide(true)
	e.back.SetFocus()
	if !fetch {
		return
	}
	ctx := e.operation
	go func() {
		rows, err := client.Exits(ctx, id)
		if ctx.Err() == nil {
			e.page.Synchronize(func() {
				if ctx.Err() != nil || e.operation != ctx {
					return
				}
				if err != nil {
					e.feedback(err, false)
					e.update(false)
					return
				}
				e.setRows(rows)
			})
		}
	}()
}

func (e *kaskadExitEditor) setRows(rows []kaskad.Exit) {
	e.loaded = true
	e.draft = kaskad.NewExitDraft(rows)
	if own := ownConfig(e.page.account, e.page.settings.DeviceID); e.id == own.ID {
		e.page.setOwnExits(rows)
	}
	e.hint.SetText(ktext("Drag to reorder. Click the pin to lock an exit.", "Перетащи выходы. Пин закрепляет один выход."))
	e.note.SetText("")
	e.update(true)
	e.page.exitSummary = kaskadCurrentExitLabel(rows)
	e.page.updateDashboard()
}

func (e *kaskadExitEditor) refreshLive(rows []kaskad.Exit, id int) {
	if !e.open || !e.loaded || e.id != id || e.saving || e.drag >= 0 {
		return
	}
	live := make(map[int]kaskad.Exit, len(rows))
	for _, row := range rows {
		live[row.ID] = row
	}
	for i := range e.draft.Rows {
		d := &e.draft.Rows[i]
		row := live[d.ID]
		d.Current, d.Alive, d.Degraded, d.StatusFresh, d.RTTMS = row.Current, row.Alive, row.Degraded, row.StatusFresh, row.RTTMS
	}
	if own := ownConfig(e.page.account, e.page.settings.DeviceID); e.id == own.ID {
		e.page.setOwnExits(rows)
	}
	e.reloadList()
}

func (e *kaskadExitEditor) feedback(err error, orderSaved bool) {
	text := ktext("Cannot save. Check your connection and retry.", "Не удалось сохранить. Проверь соединение и повтори.")
	if !e.loaded {
		text = ktext("Cannot load exits. Go back and try again.", "Не удалось загрузить выходы. Вернись назад и попробуй снова.")
		e.hint.SetText("")
	} else if orderSaved {
		text = ktext("Order saved. Pin was not saved.", "Порядок сохранён. Закрепление не сохранено.")
	}
	var httpErr *kaskad.HTTPError
	if errors.As(err, &httpErr) && httpErr.Status == 401 {
		text = ktext("Session expired. Sign in again.", "Сеанс истёк. Войди в аккаунт заново.")
	}
	kLabelColor(e.note, kAccent)
	e.note.SetText(text)
}

func (e *kaskadExitEditor) saveDraft() {
	if !e.loaded || !e.draft.Dirty() || e.saving || e.confirming {
		return
	}
	e.cancelDrag()
	e.saving = true
	e.page.requestRevision++ // drop any current-exit read started before this save
	e.note.SetText(ktext("Saving…", "Сохраняю…"))
	e.update(false)
	ctx, client, id, draft := e.operation, e.client, e.id, e.draft
	go func() {
		orderSaved, err := draft.Save(ctx, client, id)
		var rows []kaskad.Exit
		var refreshErr error
		if err == nil {
			rows, refreshErr = client.Exits(ctx, id)
		}
		if ctx.Err() != nil {
			return
		}
		e.page.Synchronize(func() {
			if e.operation != ctx || ctx.Err() != nil {
				return
			}
			e.saving, e.draft = false, draft
			if err != nil {
				if orderSaved {
					e.clearCurrent()
				}
				e.feedback(err, orderSaved)
				e.update(false)
				return
			}
			if refreshErr == nil {
				e.setRows(rows)
				e.note.SetText(ktext("Saved", "Сохранено"))
			} else {
				// The two writes succeeded. Don't resend them because the
				// subsequent status read failed.
				e.clearCurrent()
				e.note.SetText(ktext("Saved. Live status unavailable.", "Сохранено. Текущий статус недоступен."))
			}
			kLabelColor(e.note, kGreen)
			e.update(false)
			e.page.loadDashboardDetails()
		})
	}()
}

func (e *kaskadExitEditor) clearCurrent() {
	for i := range e.draft.Rows {
		e.draft.Rows[i].Current = nil
	}
	e.reloadList()
	e.page.exitSummary = ""
	e.page.updateDashboard()
}

func (e *kaskadExitEditor) requestLeave(next func()) {
	if e.saving {
		return
	}
	if e.loaded && e.draft.Dirty() {
		e.pending, e.confirming = next, true
		e.cancelDrag()
		kLabelColor(e.note, kAccent)
		e.note.SetText(ktext("Discard unsaved changes?", "Отбросить несохранённые изменения?"))
		e.update(false)
		e.stay.SetFocus()
		return
	}
	e.leave(next)
}

func (e *kaskadExitEditor) cancelLeave() {
	e.confirming, e.pending = false, nil
	e.changed()
	e.back.SetFocus()
}

func (e *kaskadExitEditor) leave(next func()) {
	if e.open {
		e.cancel()
		e.cancelDrag()
		e.open, e.confirming, e.pending = false, false, nil
		e.slide(false)
	}
	if next != nil {
		next()
	}
}

func (e *kaskadExitEditor) changed() {
	if e.draft.Dirty() {
		kLabelColor(e.note, kAccent)
		e.note.SetText(ktext("Unsaved changes", "Есть несохранённые изменения"))
	} else {
		e.note.SetText("")
	}
	e.update(false)
}

func (e *kaskadExitEditor) update(replace bool) {
	e.back.SetEnabled(!e.saving)
	e.list.SetEnabled(e.loaded && !e.saving && !e.confirming)
	e.save.SetVisible(!e.confirming)
	e.save.SetEnabled(e.loaded && e.draft.Dirty() && !e.saving)
	e.discard.SetVisible(e.confirming)
	e.stay.SetVisible(e.confirming)
	if replace {
		e.reloadList()
	}
	if !e.loaded && e.note.Text() == "" {
		e.hint.SetText(ktext("Loading exits…", "Загружаю выходы…"))
	} else if e.loaded && len(e.draft.Rows) == 0 {
		e.hint.SetText(ktext("No exits assigned to this PC.", "Для этого ПК нет доступных выходов."))
	}
	e.list.Invalidate()
}

func kAnimationsEnabled() bool {
	var enabled uint32 = 1
	const spiGetClientAreaAnimation = 0x1042
	win.SystemParametersInfo(spiGetClientAreaAnimation, 0, unsafe.Pointer(&enabled), 0)
	return enabled != 0 && !kHighContrast()
}

func (e *kaskadExitEditor) slide(open bool) {
	viewport := e.page.connectionArea
	layout := viewport.Layout().(*kaskadLayout)
	e.animation++
	revision := e.animation
	start, end := layout.slide, 0
	if open {
		end = 1000
	}
	e.page.hideCabinet(open)
	if e.page.heroCard != nil {
		e.page.heroCard.SetVisible(!open)
	}
	if open {
		height := max(e.page.homeBox.IntFrom96DPI(340), e.page.homeBox.ClientBoundsPixels().Height-e.page.homeBox.IntFrom96DPI(64))
		e.page.connectionArea.SetMinMaxSize(walk.Size{Height: height}, walk.Size{Height: height})
	} else {
		e.page.connectionArea.SetMinMaxSize(walk.Size{}, walk.Size{})
	}
	e.frame.SetVisible(true)
	e.page.connectionMenu.SetVisible(true)
	finish := func() {
		layout.slide = end
		e.frame.SetVisible(open)
		e.page.connectionMenu.SetVisible(!open)
		viewport.RequestLayout()
		if !open {
			e.page.hideCabinet(false)
			if e.page.heroCard != nil {
				e.page.heroCard.SetVisible(true)
			}
			if e.page.cabinet != nil && e.page.cabinet.exits.changeBtn != nil {
				e.page.cabinet.exits.changeBtn.SetFocus()
			}
		}
	}
	if start == end || !kAnimationsEnabled() {
		finish()
		return
	}
	const duration = 190 * time.Millisecond
	epoch := time.Now()
	viewport.RequestLayout()
	go func() {
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-e.page.ctx.Done():
				return
			case tick := <-ticker.C:
				t := min(float64(tick.Sub(epoch))/float64(duration), 1)
				e.page.Synchronize(func() {
					if e.animation != revision || e.page.ctx.Err() != nil {
						return
					}
					if t == 1 {
						finish()
						return
					}
					s := 1 - (1-t)*(1-t)*(1-t)
					layout.slide = start + int(s*float64(end-start))
					viewport.RequestLayout()
				})
				if t == 1 {
					return
				}
			}
		}
	}()
}
