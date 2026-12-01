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
	setup, rollback           *walk.PushButton
	busy                      bool
	enablePending             bool
	disablePending            bool
}

func (p *advancedPage) buildTestDriver(parent walk.Container) (*testDriverPage, error) {
	b := kaskadUI{}
	d := &testDriverPage{Composite: b.column(parent, 24, kSurface), page: p}
	card := b.cardFrame(d.Composite)
	inner := b.column(card, 12, kCard)
	b.label(inner, ktext("Test driver", "Тестовый драйвер"), kText, 15)
	b.label(inner, ktext("Required for the experimental “Only selected apps use VPN” mode.",
		"Нужен для экспериментального режима «Только выбранные приложения через VPN»."), kMuted, 0)
	d.certificate = b.label(inner, "", kText, 0)
	d.mode = b.label(inner, "", kText, 0)
	d.notice = b.label(inner, "", kMuted, 0)
	actions := b.row(inner)
	d.setup = b.button(actions, ktext("Configure test driver", "Настроить тестовый драйвер"), true, func() { d.changeSetup(true) })
	d.rollback = b.button(actions, ktext("Undo setup", "Отменить настройку"), false, func() { d.changeSetup(false) })
	if b.err == nil {
		d.setup.SetMinMaxSize(walk.Size{Width: 224, Height: 32}, walk.Size{Width: 224, Height: 32})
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
	enabling := (status.EnablePending || d.enablePending) && (!status.TestModeKnown || !status.TestMode)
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

	installed := appVPNDriverInstalled()
	blocked := status.SecureBoot && !status.TestMode
	ready := status.TestMode && status.CertificateInstalled
	notice := ktext("Setup requires administrator rights and may require restarting Windows.",
		"Для настройки нужны права администратора. Может потребоваться перезагрузка Windows.")
	switch {
	case d.busy:
		notice = ktext("Configuring…", "Выполняется настройка…")
	case enabling || disabling:
		notice = ktext("Restart Windows to apply the change.", "Перезагрузите Windows, чтобы применить настройку.")
	case !installed:
		notice = ktext("The test driver is missing from this installation.", "Тестовый драйвер отсутствует в этой установке.")
	case blocked:
		notice = ktext("Secure Boot blocks Windows test mode.", "Безопасная загрузка (Secure Boot) блокирует тестовый режим Windows.")
	case ready:
		notice = ""
	case !IsAdmin:
		notice = ktext("An administrator account is required to configure the test driver.",
			"Настроить тестовый драйвер можно из учётной записи администратора.")
	}
	d.notice.SetText(notice)
	d.notice.SetVisible(notice != "")
	d.setup.SetEnabled(IsAdmin && installed && !blocked && !ready && !disabling && !(enabling && status.CertificateInstalled) && !d.busy)
	d.rollback.SetEnabled(IsAdmin && !d.busy && (status.CertificatePresent || enabling || (status.TestMode && !disabling)))
}

func (d *testDriverPage) changeSetup(enable bool) {
	d.refresh()
	if (enable && !d.setup.Enabled()) || (!enable && !d.rollback.Enabled()) {
		return
	}
	title := ktext("Configure test driver", "Настроить тестовый драйвер")
	message := ktext(
		"Install the DEEPS KASKAD test certificate into the computer’s trusted stores and enable Windows test mode?\n\nTest mode lowers protection by allowing Windows to load test-signed drivers. If it is enabled now, restart Windows manually.",
		"Установить тестовый сертификат DEEPS KASKAD в доверенные хранилища компьютера и включить тестовый режим Windows?\n\nТестовый режим снижает защиту: Windows сможет загружать драйверы с тестовой подписью. Если режим будет включён сейчас, перезагрузите Windows вручную.")
	if !enable {
		title = ktext("Undo test driver setup", "Отменить настройку тестового драйвера")
		message = ktext(
			"Remove the DEEPS KASKAD test certificate and disable Windows test mode?\n\nThis is a system-wide setting. After the change, the experimental VPN mode and other test-signed drivers may stop working. If a restart is required, restart Windows manually.",
			"Удалить тестовый сертификат DEEPS KASKAD и выключить тестовый режим Windows?\n\nЭта настройка действует на всю систему. После изменения экспериментальный режим VPN и другие драйверы с тестовой подписью могут перестать работать. Если потребуется перезагрузка, выполните её вручную.")
	}
	if walk.MsgBox(d.Form(), title, message, walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
		return
	}

	d.busy = true
	d.refresh()
	go func() {
		restart, err := manager.IPCClientTestDriverSetup(enable)
		if d.page.ctx.Err() != nil {
			return
		}
		d.page.Synchronize(func() {
			if d.page.ctx.Err() != nil {
				return
			}
			d.busy = false
			if restart {
				d.enablePending = enable
				d.disablePending = !enable
			}
			d.refresh()
			if err != nil {
				showErrorCustom(d.Form(), title, err.Error())
			}
		})
	}()
}
