package ui

import (
	"errors"

	"deepskaskad/windows/installer/app-vpn-driver"
	"deepskaskad/windows/l18n"
	"github.com/lxn/walk"
	"golang.org/x/sys/windows"
)

type testDriverPage struct {
	*walk.Composite
	page                      *advancedPage
	certificate, mode, notice *walk.TextLabel
	setup                     *walk.PushButton
	busy, restartRequired     bool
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
	d.setup = b.button(actions, ktext("Configure test driver", "Настроить тестовый драйвер"), true, d.configure)
	if b.err == nil {
		d.setup.SetMinMaxSize(walk.Size{Width: 224, Height: 32}, walk.Size{Width: 224, Height: 32})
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
	case status.CertificateKnown:
		certificate = ktext("Test certificate: not installed", "Тестовый сертификат: не установлен")
	}
	d.certificate.SetText(certificate)

	mode := ktext("Windows test mode: status unavailable", "Тестовый режим Windows: не удалось проверить")
	switch {
	case status.TestMode:
		d.restartRequired = false
		mode = ktext("Windows test mode: active", "Тестовый режим Windows: включён")
	case status.RestartRequired || d.restartRequired:
		mode = ktext("Windows test mode: restart required", "Тестовый режим Windows: требуется перезагрузка")
	case status.TestModeKnown:
		mode = ktext("Windows test mode: off", "Тестовый режим Windows: выключен")
	}
	d.mode.SetText(mode)

	installed := appVPNDriverInstalled()
	blocked := status.SecureBoot && !status.TestMode
	ready := status.TestMode && status.CertificateInstalled
	waiting := (status.RestartRequired || d.restartRequired) && status.CertificateInstalled
	notice := ktext("Setup requires administrator rights and may require restarting Windows.",
		"Для настройки нужны права администратора. Может потребоваться перезагрузка Windows.")
	switch {
	case d.busy:
		notice = ktext("Configuring…", "Выполняется настройка…")
	case !installed:
		notice = ktext("The test driver is missing from this installation.", "Тестовый драйвер отсутствует в этой установке.")
	case blocked:
		notice = ktext("Secure Boot blocks Windows test mode.", "Безопасная загрузка (Secure Boot) блокирует тестовый режим Windows.")
	case waiting:
		notice = ktext("Restart Windows to apply the change.", "Перезагрузите Windows, чтобы применить настройку.")
	case ready:
		notice = ""
	case !IsAdmin:
		notice = ktext("An administrator account is required to configure the test driver.",
			"Настроить тестовый драйвер можно из учётной записи администратора.")
	}
	d.notice.SetText(notice)
	d.notice.SetVisible(notice != "")
	d.setup.SetEnabled(IsAdmin && installed && !blocked && !ready && !waiting && !d.busy)
}

func (d *testDriverPage) configure() {
	d.refresh()
	if !d.setup.Enabled() {
		return
	}
	title := ktext("Configure test driver", "Настроить тестовый драйвер")
	message := ktext(
		"Install the DEEPS KASKAD test certificate into the computer’s trusted stores and enable Windows test mode?\n\nTest mode lowers protection by allowing Windows to load test-signed drivers. If it is enabled now, restart Windows manually.",
		"Установить тестовый сертификат DEEPS KASKAD в доверенные хранилища компьютера и включить тестовый режим Windows?\n\nТестовый режим снижает защиту: Windows сможет загружать драйверы с тестовой подписью. Если режим будет включён сейчас, перезагрузите Windows вручную.")
	if walk.MsgBox(d.Form(), title, message, walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
		return
	}

	language := "en"
	if l18n.IsRussian() {
		language = "ru"
	}
	d.busy = true
	d.refresh()
	process, err := appvpndriver.StartSetup(windows.HWND(d.Form().Handle()), language)
	if err != nil {
		d.busy = false
		d.refresh()
		if !errors.Is(err, windows.ERROR_CANCELLED) {
			showErrorCustom(d.Form(), title, err.Error())
		}
		return
	}
	go func() {
		defer windows.CloseHandle(process)
		_, err := windows.WaitForSingleObject(process, windows.INFINITE)
		var code uint32
		if err == nil {
			err = windows.GetExitCodeProcess(process, &code)
		}
		if d.page.ctx.Err() != nil {
			return
		}
		d.page.Synchronize(func() {
			if d.page.ctx.Err() != nil {
				return
			}
			d.busy = false
			d.restartRequired = code == appvpndriver.ExitRestart
			d.refresh()
			if err != nil {
				showErrorCustom(d.Form(), title, err.Error())
			} else if code != 0 && code != appvpndriver.ExitFailed && code != appvpndriver.ExitRestart {
				showErrorCustom(d.Form(), title, ktext("Setup ended unexpectedly.", "Настройка завершилась неожиданно."))
			}
		})
	}()
}
