package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
	"golang.org/x/sys/windows/registry"
)

// splitTunnelConflict names a split tunnel driver installed by another VPN
// client. Both drivers expose the same device, so the app exclusions cannot
// run until the other driver is removed.
func splitTunnelConflict() string {
	for _, name := range []string{"MullvadVPN", "mullvad-split-tunnel", "AmneziaVPNSplitTunnel", "AmneziaWGAppSplit"} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
		if err == nil {
			key.Close()
			return name
		}
	}
	return ""
}

func splitTunnelConflictText(name string) string {
	return fmt.Sprintf(ktext("Split tunneling is unavailable: another VPN client's driver is installed (%s). Remove it and restart Windows, or clear the app exclusions.",
		"Раздельный туннель недоступен: установлен драйвер другого VPN-клиента (%s). Удалите его и перезагрузите Windows либо очистите список приложений."), name)
}

func appVPNDriverInstalled() bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\DEEPSKASKADAppVPN`, registry.QUERY_VALUE)
	if err == nil {
		key.Close()
		return true
	}
	// The MSI installs the image and may remove the service during upgrade.
	// The client creates the service when the mode starts.
	root := os.Getenv("SystemRoot")
	if root == "" {
		return false
	}
	_, err = os.Stat(filepath.Join(root, "System32", "drivers", "DEEPSKASKADAppVPN.sys"))
	return err == nil
}

func pickAppSelection(owner walk.Form, current []string, vpnOnly, disabled bool) (apps []string, only, off bool, err error) {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		return nil, false, false, err
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Application routing", "Маршрутизация приложений"))
	dlg.SetMinMaxSize(walk.Size{Width: 620, Height: 390}, walk.Size{})
	styleKaskadDialog(dlg)
	b := kaskadUI{}
	b.surface(dlg, kBackground)
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 16, HFar: 18, VFar: 16})
	layout.SetSpacing(8)
	dlg.SetLayout(layout)

	enabled := !disabled
	only = vpnOnly
	b.label(dlg, ktext("APPLICATION ROUTING", "МАРШРУТИЗАЦИЯ ПРИЛОЖЕНИЙ"), kMuted, 9)
	row := b.row(dlg)
	b.label(row, ktext("Enable app routing", "Маршрутизация приложений"), kText, 0)
	walk.NewHSpacer(row)
	var enabledToggle, modeToggle *walk.PushButton
	enabledToggle = b.button(row, "", false, func() { enabled = !enabled; enabledToggle.Invalidate() })
	enabledToggle.SetMinMaxSize(walk.Size{Width: 50, Height: 24}, walk.Size{Width: 50, Height: 24})
	modeRow := b.row(dlg)
	b.label(modeRow, ktext("Only selected apps use VPN (experimental)", "Только выбранные приложения через VPN (эксперимент)"), kText, 0)
	walk.NewHSpacer(modeRow)
	modeToggle = b.button(modeRow, "", false, func() { only = !only; modeToggle.Invalidate() })
	modeToggle.SetMinMaxSize(walk.Size{Width: 50, Height: 24}, walk.Size{Width: 50, Height: 24})
	modeToggle.SetEnabled(vpnOnly || appVPNDriverInstalled())
	hint := b.label(dlg, "", kMuted, 0)
	setToggle := func(button *walk.PushButton, on bool) {
		style, text := kButtonToggleOff, ktext("Off", "Выкл.")
		if on {
			style, text = kButtonToggleOn, ktext("On", "Вкл.")
		}
		button.SetText(text)
		styleKaskadButtonMode(button.Parent(), button, style)
		button.Invalidate()
	}
	updateHint := func() {
		setToggle(enabledToggle, enabled)
		setToggle(modeToggle, only)
		if !enabled {
			hint.SetText(ktext("App routing is off. The list is saved.", "Маршрутизация выключена. Список приложений сохранится."))
		} else if only {
			hint.SetText(ktext("Other apps and system DNS connect directly. Individual switches are on the Applications page.", "Остальные приложения и системный DNS идут напрямую. Отдельные тумблеры находятся на странице «Приложения»."))
		} else {
			hint.SetText(ktext("Listed apps connect directly. Individual switches are on the Applications page.", "Приложения из этого списка подключаются напрямую. Отдельные тумблеры находятся на странице «Приложения»."))
		}
	}
	updateHint()
	enabledToggle.Clicked().Attach(updateHint)
	modeToggle.Clicked().Attach(updateHint)
	b.label(dlg, ktext("APPLICATIONS", "ПРИЛОЖЕНИЯ"), kMuted, 9)

	list, err := walk.NewListBox(dlg)
	if err != nil {
		return nil, false, false, err
	}
	apps = append(make([]string, 0, len(current)), current...)
	if err := list.SetModel(apps); err != nil {
		return nil, false, false, err
	}

	buttons := b.row(dlg)
	add := b.button(buttons, ktext("Add apps…", "Добавить приложения…"), false, func() {})
	remove := b.button(buttons, ktext("Remove", "Удалить"), false, func() {})
	walk.NewHSpacer(buttons)
	cancel := b.button(buttons, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	ok := b.button(buttons, ktext("Save", "Сохранить"), true, func() {
		if enabled && len(apps) == 0 {
			showWarningCustom(dlg, ktext("No applications selected", "Приложения не выбраны"), ktext("Add an application or switch app routing off.", "Добавьте приложение или выключите маршрутизацию приложений."))
			return
		}
		off = !enabled
		dlg.Accept()
	})
	if b.err != nil {
		return nil, false, false, b.err
	}
	dlg.SetDefaultButton(ok)
	dlg.SetCancelButton(cancel)

	updateButtons := func() {
		add.SetEnabled(len(apps) < conf.MaxExcludedApps)
		remove.SetEnabled(list.CurrentIndex() >= 0)
	}
	updateButtons()
	list.CurrentIndexChanged().Attach(updateButtons)

	add.Clicked().Attach(func() {
		if !only && enabled {
			if name := splitTunnelConflict(); name != "" {
				showWarningCustom(dlg, ktext("Split tunneling is unavailable", "Раздельный туннель недоступен"), splitTunnelConflictText(name))
				return
			}
		}
		chosen, err := pickInstalledApps(dlg, apps)
		if showError(err, dlg) || chosen == nil {
			return
		}
		apps = append(apps, chosen...)
		list.SetModel(apps)
		list.SetCurrentIndex(len(apps) - 1)
		updateButtons()
	})

	remove.Clicked().Attach(func() {
		index := list.CurrentIndex()
		if index < 0 || index >= len(apps) {
			return
		}
		apps = append(apps[:index], apps[index+1:]...)
		list.SetModel(apps)
		if len(apps) > 0 {
			list.SetCurrentIndex(min(index, len(apps)-1))
		}
		updateButtons()
	})

	if dlg.Run() == walk.DlgCmdOK {
		return apps, only, off, nil
	}
	return nil, false, false, nil
}
