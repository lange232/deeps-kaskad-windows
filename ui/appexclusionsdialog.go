package ui

import (
	"path/filepath"
	"strings"

	"deepskaskad/windows/l18n"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
)

func pickExcludedApps(owner walk.Form, current []string) ([]string, error) {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		return nil, err
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Apps outside the VPN", "Приложения мимо VPN"))
	dlg.SetMinMaxSize(walk.Size{Width: 560, Height: 300}, walk.Size{})
	dlg.SetLayout(walk.NewVBoxLayout())

	hint, err := walk.NewTextLabel(dlg)
	if err != nil {
		return nil, err
	}
	hint.SetText(ktext("Listed apps connect directly.", "Приложения из этого списка подключаются напрямую."))

	list, err := walk.NewListBox(dlg)
	if err != nil {
		return nil, err
	}
	apps := append(make([]string, 0, len(current)), current...)
	if err := list.SetModel(apps); err != nil {
		return nil, err
	}

	buttons, err := walk.NewComposite(dlg)
	if err != nil {
		return nil, err
	}
	buttons.SetLayout(walk.NewHBoxLayout())
	buttons.Layout().SetMargins(walk.Margins{})

	add, err := walk.NewPushButton(buttons)
	if err != nil {
		return nil, err
	}
	add.SetText(ktext("&Add .exe…", "&Добавить .exe…"))
	remove, err := walk.NewPushButton(buttons)
	if err != nil {
		return nil, err
	}
	remove.SetText(ktext("&Remove", "&Удалить"))
	walk.NewHSpacer(buttons)
	ok, err := walk.NewPushButton(buttons)
	if err != nil {
		return nil, err
	}
	ok.SetText(l18n.Sprintf("OK"))
	ok.Clicked().Attach(dlg.Accept)
	cancel, err := walk.NewPushButton(buttons)
	if err != nil {
		return nil, err
	}
	cancel.SetText(l18n.Sprintf("Cancel"))
	cancel.Clicked().Attach(dlg.Cancel)
	dlg.SetDefaultButton(ok)
	dlg.SetCancelButton(cancel)

	updateButtons := func() {
		add.SetEnabled(len(apps) < conf.MaxExcludedApps)
		remove.SetEnabled(list.CurrentIndex() >= 0)
	}
	updateButtons()
	list.CurrentIndexChanged().Attach(updateButtons)

	add.Clicked().Attach(func() {
		picker := walk.FileDialog{
			Title:  ktext("Choose an executable", "Выберите исполняемый файл"),
			Filter: ktext("Windows applications (*.exe)|*.exe", "Приложения Windows (*.exe)|*.exe"),
		}
		chosen, err := picker.ShowOpen(dlg)
		if showError(err, dlg) || !chosen {
			return
		}
		path := filepath.Clean(picker.FilePath)
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".exe") {
			showWarningCustom(dlg, ktext("Invalid executable", "Недопустимый файл"), ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске."))
			return
		}
		for i, existing := range apps {
			if strings.EqualFold(existing, path) {
				list.SetCurrentIndex(i)
				return
			}
		}
		apps = append(apps, path)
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
		return apps, nil
	}
	return nil, nil
}
