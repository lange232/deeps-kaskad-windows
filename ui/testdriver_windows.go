package ui

import (
	"deepskaskad/windows/installer/app-vpn-driver"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
)

type testDriverPage struct {
	*walk.Composite
	page                      *advancedPage
	certificate, mode, notice *walk.TextLabel
	rollback                  *walk.PushButton
	busy                      bool
	disablePending            bool
}

func (p *advancedPage) buildTestDriver(parent walk.Container) (*testDriverPage, error) {
	b := kaskadUI{}
	d := &testDriverPage{Composite: b.column(parent, 24, kSurface), page: p}
	card := b.cardFrame(d.Composite)
	inner := b.column(card, 12, kCard)
	b.label(inner, ktext("Test driver", "Тестовый драйвер"), kText, 15)
	b.label(inner, ktext("Only the retired prototype driver needed this. Use Undo setup to restore Windows.",
		"Это требовалось только прежнему опытному драйверу. Нажмите «Отменить настройку», чтобы вернуть Windows в исходное состояние."), kMuted, 0)
	d.certificate = b.label(inner, "", kText, 0)
	d.mode = b.label(inner, "", kText, 0)
	d.notice = b.label(inner, "", kMuted, 0)
	actions := b.row(inner)
	d.rollback = b.button(actions, ktext("Undo setup", "Отменить настройку"), false, d.undoSetup)
	if b.err == nil {
		d.rollback.SetMinMaxSize(walk.Size{Width: 160, Height: 32}, walk.Size{Width: 160, Height: 32})
		_, b.err = walk.NewHSpacer(actions)
	}
	b.spacer(d.Composite)
	return d, b.err
}

func (d *testDriverPage) refresh() {
	status := appvpndriver.ReadStatus()
	certificate := ktext("Test certificate: status unavailable", "Тестовый сертификат: не удалось проверить")
	switch {
	case status.CertificateInstalled:
		certificate = ktext("Test certificate: installed", "Тестовый сертификат: установлен")
	case status.CertificatePresent:
		certificate = ktext("Test certificate: found in only one checked store", "Тестовый сертификат: найден только в одном из проверенных хранилищ")
	case status.CertificateKnown:
		certificate = ktext("Test certificate: not installed", "Тестовый сертификат: не установлен")
	}
	d.certificate.SetText(certificate)

	disabling := (status.DisablePending || d.disablePending) && (!status.TestModeKnown || status.TestMode)
	enabling := status.EnablePending && (!status.TestModeKnown || !status.TestMode)
	mode := ktext("Windows test mode: status unavailable", "Тестовый режим Windows: не удалось проверить")
	switch {
	case disabling:
		mode = ktext("Windows test mode: will turn off after restart", "Тестовый режим Windows: выключится после перезагрузки")
	case enabling:
		mode = ktext("Windows test mode: will turn on after restart", "Тестовый режим Windows: включится после перезагрузки")
	case status.TestMode:
		mode = ktext("Windows test mode: active", "Тестовый режим Windows: включён")
	case status.TestModeKnown:
		mode = ktext("Windows test mode: off", "Тестовый режим Windows: выключен")
	}
	d.mode.SetText(mode)

	legacySetup := status.CertificatePresent || status.EnablePending
	notice := ""
	switch {
	case d.busy:
		notice = ktext("Configuring…", "Выполняется настройка…")
	case disabling:
		notice = ktext("Restart Windows to apply the change.", "Перезагрузите Windows, чтобы применить настройку.")
	case legacySetup && !IsAdmin:
		notice = ktext("Administrator rights are required to undo the old setup.",
			"Для отмены прежней настройки нужны права администратора.")
	}
	d.notice.SetText(notice)
	d.notice.SetVisible(notice != "")
	d.rollback.SetEnabled(IsAdmin && !d.busy && legacySetup)
}

func (d *testDriverPage) undoSetup() {
	d.refresh()
	if !d.rollback.Enabled() {
		return
	}
	title := ktext("Undo test driver setup", "Отменить настройку тестового драйвера")
	message := ktext(
		"Remove the DEEPS KASKAD test certificate and disable Windows test mode? Other test-signed drivers may stop working after you restart Windows.",
		"Удалить тестовый сертификат DEEPS KASKAD и выключить тестовый режим Windows? Другие драйверы с тестовой подписью могут перестать работать после перезагрузки.")
	if walk.MsgBox(d.Form(), title, message, walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
		return
	}

	d.busy = true
	d.refresh()
	go func() {
		restart, err := manager.IPCClientTestDriverSetup(false)
		if d.page.ctx.Err() != nil {
			return
		}
		d.page.Synchronize(func() {
			if d.page.ctx.Err() != nil {
				return
			}
			d.busy = false
			if restart {
				d.disablePending = true
			}
			d.refresh()
			if err != nil {
				showErrorCustom(d.Form(), title, err.Error())
			}
		})
	}()
}
