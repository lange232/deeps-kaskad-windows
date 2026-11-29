package ui

import (
	"errors"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

const maxVisibleExits = 5

type kaskadExitList struct {
	cabinetSettings
	page                       *kaskadPage
	list                       *walk.ListBox
	draft                      kaskad.ExitDraft
	loaded, saving             bool
	drag, drop, edge, pointerY int
	dpi                        int
	listBrush                  uintptr
}

func newKaskadExitList(page *kaskadPage, parent walk.Container, b *kaskadUI) *kaskadExitList {
	e := &kaskadExitList{page: page, drag: -1, drop: -1}
	e.cabinetSettings = newCabinetSettings(parent, b, ktext("INTERNET EXITS", "ИНТЕРНЕТ-ВЫХОДЫ"),
		ktext("Drag to reorder. Use the pin to lock an exit or return to automatic selection.",
			"Перетащите выходы, чтобы изменить порядок. Булавка закрепляет выход или возвращает автоматический выбор."),
		e.applyDraft, nil)
	if b.err == nil {
		e.list, b.err = walk.NewListBoxWithStyle(e.body, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS)
	}
	if b.err == nil {
		b.err = e.installList()
	}
	if b.err == nil {
		e.reset(false)
	}
	return e
}

func (e *kaskadExitList) reset(loading bool) {
	e.cancelDrag()
	e.draft = kaskad.ExitDraft{}
	e.loaded, e.saving = false, false
	e.feedback("", kMuted)
	text := ktext("No internet exits are granted.", "Интернет-выходы не выданы.")
	if loading {
		text = ktext("Loading…", "Загрузка…")
	}
	e.showRows(0, 0, text, e.list)
	e.reloadList()
	e.updateControls()
}

func (e *kaskadExitList) setRows(rows []kaskad.Exit, err error) {
	if e.saving || e.drag >= 0 {
		return
	}
	if err != nil {
		e.clearCurrent()
		if !e.loaded {
			e.showRows(0, 0, ktext("Could not load exits.", "Не удалось загрузить выходы."), e.list)
		}
		return
	}
	selection := e.selectedID()
	wasDirty := e.draft.Dirty()
	e.draft.Refresh(rows)
	e.loaded = true
	count := len(rows)
	e.showRows(count, min(count, maxVisibleExits)*cabinetRowHeight+4,
		ktext("No internet exits are granted.", "Интернет-выходы не выданы."), e.list)
	e.reloadList()
	if selection > 0 {
		selected := -1
		for i, row := range e.draft.Rows {
			if row.ID == selection {
				selected = i
				break
			}
		}
		e.list.SetCurrentIndex(selected)
	}
	if wasDirty && !e.draft.Dirty() {
		e.feedback("", kMuted)
	}
	e.page.exitSummary = kaskadCurrentExitLabel(rows)
	e.updateControls()
}

func (e *kaskadExitList) selectedID() int {
	if index := e.list.CurrentIndex(); index >= 0 && index < len(e.draft.Rows) {
		return e.draft.Rows[index].ID
	}
	return 0
}

func (e *kaskadExitList) clearCurrent() {
	for i := range e.draft.Rows {
		e.draft.Rows[i].Current = nil
	}
	e.page.exitSummary = ""
	e.reloadList()
}

func (e *kaskadExitList) applyDraft() {
	p := e.page
	client, id := p.client, p.ownConfig().ID
	if client == nil || id <= 0 || p.busy || !e.loaded || !e.draft.Dirty() || e.saving {
		return
	}
	e.cancelDrag()
	e.saving = true
	e.progress(ktext("Saving…", "Сохраняем…"))
	draft := e.draft
	p.run(func() (func(), error) {
		orderSaved, err := draft.Save(p.ctx, client, id)
		var rows []kaskad.Exit
		var refreshErr error
		if err == nil {
			rows, refreshErr = client.Exits(p.ctx, id)
		}
		return func() {
			if p.client != client || p.ownConfig().ID != id {
				return
			}
			e.saving, e.draft = false, draft
			switch {
			case err != nil:
				text := cabinetSaveError(err)
				if orderSaved {
					e.clearCurrent()
					text = ktext("Order saved. Could not save the pin. Apply again to retry.",
						"Порядок сохранён. Закрепление не сохранено. Нажмите «Применить» ещё раз.")
				}
				e.feedback(text, kAccent)
			case refreshErr != nil:
				e.clearCurrent()
				e.feedback(ktext("Current exit is unavailable.", "Не удалось узнать текущий выход."), kAccent)
			default:
				e.setRows(rows, nil)
				e.feedback("", kMuted)
			}
		}, nil
	})
}

func cabinetSaveError(err error) string {
	var failure *kaskad.HTTPError
	if errors.As(err, &failure) && failure.Status == 401 {
		return ktext("Session expired. Sign in again.", "Сеанс истёк. Войдите в аккаунт заново.")
	}
	return ktext("Could not save. Check your connection and retry.", "Не удалось сохранить. Проверьте соединение и повторите попытку.")
}

func (e *kaskadExitList) changed() {
	e.feedback("", kMuted)
	e.updateControls()
}

func (e *kaskadExitList) updateControls() {
	e.apply.SetEnabled(e.loaded && e.draft.Dirty() && !e.saving && !e.page.busy)
	e.list.SetEnabled(e.loaded && !e.saving)
}
