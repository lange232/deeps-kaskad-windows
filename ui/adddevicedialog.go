package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lxn/walk"
)

// promptDeviceName asks for the optional configuration name. The panel limits
// names to 32 characters, so the dialog shows the same limit and validates
// before closing.
func promptDeviceName(owner walk.Form) (string, bool) {
	b := kaskadUI{}
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		showError(err, owner)
		return "", false
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Add device", "Добавить устройство"))
	dlg.SetIcon(owner.Icon())
	enableKaskadTitleBar(dlg)
	b.surface(dlg, kSurface)
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 14, HFar: 18, VFar: 14})
	layout.SetSpacing(8)
	dlg.SetLayout(layout)
	dlg.SetMinMaxSize(walk.Size{Width: 420, Height: 220}, walk.Size{Width: 420, Height: 220})

	b.label(dlg, ktext("Name (optional)", "Имя (необязательно)"), kText, 0)
	edit := b.input(dlg)
	if b.err == nil {
		edit.SetCueBanner(ktext("e.g. phone", "например phone"))
	}
	row := b.row(dlg)
	hint := b.label(row, "", kMuted, 0)
	if b.err == nil {
		hint.SetText(ktext("Latin letters, digits, dot and dash, up to 32 characters.", "Латиница, цифры, точка и дефис, до 32 символов."))
		_, b.err = walk.NewHSpacer(row)
	}
	counter := b.label(row, "0/32", kMuted, 0)
	message := b.label(dlg, "", kAccent, 0)
	if b.err == nil {
		message.SetVisible(false)
	}
	buttons := b.row(dlg)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(buttons)
	}
	var name string
	accepted := false
	create := b.button(buttons, ktext("Create", "Создать"), true, func() {
		value := strings.TrimSpace(edit.Text())
		if value != "" && !deviceNamePattern.MatchString(value) {
			message.SetText(ktext("Name: latin letters, digits, dot and dash, up to 32 characters.", "Имя: латиница, цифры, точка и дефис, до 32 символов."))
			message.SetVisible(true)
			dlg.RequestLayout()
			return
		}
		name, accepted = value, true
		dlg.Accept()
	})
	cancel := b.button(buttons, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	if b.err != nil {
		showError(b.err, owner)
		return "", false
	}
	dlg.SetDefaultButton(create)
	dlg.SetCancelButton(cancel)
	edit.TextChanged().Attach(func() {
		counter.SetText(fmt.Sprintf("%d/32", utf8.RuneCountInString(strings.TrimSpace(edit.Text()))))
	})
	edit.SetFocus()
	dlg.Run()
	return name, accepted
}
