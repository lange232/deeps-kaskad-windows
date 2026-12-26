//go:build windows

package uiwails

import (
	"strings"
	"time"

	"deepskaskad/windows/uiwails/dashboard"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// dialogCancelled reports the result Wails returns when a native file dialog
// is closed without a selection. Closing a picker is not a failure, so callers
// treat it as an empty selection instead of showing an error.
//
// Wails does not export its cfd.ErrorCancelled value, so the message is the
// only identifier available. The Wails version is pinned in go.mod; a test in
// this package would still be Windows-only.
func dialogCancelled(err error) bool {
	return err != nil && err.Error() == "cancelled by user"
}

// confirm shows a native modal question dialog and reports the choice. The
// call blocks until the user answers.
func (host *dashboardHost) confirm(title, message, yesLabel, noLabel string) bool {
	if host.questionDialog != nil {
		return host.questionDialog(title, message, yesLabel, noLabel)
	}
	if host.app == nil {
		return false
	}
	confirmed := false
	dialog := host.app.Dialog.Question()
	dialog.SetTitle(title)
	dialog.SetMessage(message)
	if window := host.window(); window != nil {
		dialog.AttachToWindow(window)
	}
	yes := dialog.AddButton(yesLabel)
	yes.OnClick(func() { confirmed = true })
	no := dialog.AddButton(noLabel)
	no.OnClick(func() {})
	dialog.SetDefaultButton(no)
	dialog.SetCancelButton(no)
	dialog.Show()
	return confirmed
}

// confirmReconnect asks for consent before an operation reconnects the VPN.
func (host *dashboardHost) confirmReconnect() bool {
	return host.confirm(
		ktext("Reconnect the VPN?", "Переподключить VPN?"),
		ktext("The VPN will reconnect and current connections will drop. Continue?",
			"VPN будет переподключён, текущие соединения оборвутся. Продолжить?"),
		ktext("Reconnect", "Переподключить"), ktext("Cancel", "Отмена"))
}

// openFileDialog creates a native file picker with the shared flags and window
// attachment used by every picker.
func (host *dashboardHost) openFileDialog(window *application.WebviewWindow, title string, filters []application.FileFilter) *application.OpenFileDialogStruct {
	dialog := host.app.Dialog.OpenFile()
	dialog.SetTitle(title)
	for _, filter := range filters {
		dialog.AddFilter(filter.DisplayName, filter.Pattern)
	}
	dialog.CanChooseFiles(true)
	dialog.CanChooseDirectories(false)
	if window != nil {
		dialog.AttachToWindow(window)
	}
	return dialog
}

// pickExecutable asks Windows for one .exe. Wails marshals the dialog to its
// main thread, so this is safe from an HTTP handler.
func (host *dashboardHost) pickExecutable() (string, error) {
	dialog := host.executableDialog(host.window())
	path, err := dialog.PromptForSingleSelection()
	if dialogCancelled(err) {
		return "", nil
	}
	if err != nil || path == "" {
		return "", err
	}
	if !dashboard.ValidAppPath(path) {
		return "", dashboard.ErrAppPath
	}
	return path, nil
}

// pickExecutables allows selecting several applications at once, like the
// native "Add apps…" flow.
func (host *dashboardHost) pickExecutables(window *application.WebviewWindow) ([]string, error) {
	dialog := host.executableDialog(window)
	paths, err := dialog.PromptForMultipleSelection()
	if dialogCancelled(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if !dashboard.ValidAppPath(path) {
			return nil, dashboard.ErrAppPath
		}
	}
	return paths, nil
}

func (host *dashboardHost) executableDialog(window *application.WebviewWindow) *application.OpenFileDialogStruct {
	return host.openFileDialog(window,
		ktext("Choose an executable", "Выберите исполняемый файл"),
		[]application.FileFilter{{
			DisplayName: ktext("Windows applications (*.exe)", "Приложения Windows (*.exe)"),
			Pattern:     "*.exe",
		}})
}

func (host *dashboardHost) pickConfigFiles() ([]string, error) {
	dialog := host.openFileDialog(host.window(),
		ktext("Import tunnel(s) from file", "Импорт туннелей из файла"),
		[]application.FileFilter{
			{
				DisplayName: ktext("Configuration files (*.zip, *.conf)", "Файлы конфигурации (*.zip, *.conf)"),
				Pattern:     "*.zip;*.conf",
			},
			{
				DisplayName: ktext("All files (*.*)", "Все файлы (*.*)"),
				Pattern:     "*.*",
			},
		})
	paths, err := dialog.PromptForMultipleSelection()
	if dialogCancelled(err) {
		return nil, nil
	}
	return paths, err
}

// pickSavePath shows the shared save dialog and appends extension when the
// user did not type it.
func (host *dashboardHost) pickSavePath(title, filename string, filters []application.FileFilter, extension string) (string, error) {
	options := &application.SaveFileDialogOptions{
		Title:    title,
		Filename: filename,
		Filters:  filters,
	}
	if window := host.window(); window != nil {
		options.Window = window
	}
	dialog := host.app.Dialog.SaveFileWithOptions(options)
	path, err := dialog.PromptForSingleSelection()
	if dialogCancelled(err) {
		return "", nil
	}
	if err != nil || path == "" {
		return "", err
	}
	return withFileExtension(path, extension), nil
}

func withFileExtension(path, extension string) string {
	if !strings.HasSuffix(strings.ToLower(path), extension) {
		return path + extension
	}
	return path
}

func (host *dashboardHost) pickZipTarget() (string, error) {
	return host.pickSavePath(
		ktext("Export tunnels to zip", "Экспорт туннелей в zip"),
		"deeps-kaskad-tunnels.zip",
		[]application.FileFilter{{
			DisplayName: ktext("Configuration ZIP files (*.zip)", "Архивы конфигураций (*.zip)"),
			Pattern:     "*.zip",
		}}, ".zip")
}

func (host *dashboardHost) pickLogTarget() (string, error) {
	return host.pickSavePath(
		ktext("Export log to file", "Экспорт журнала в файл"),
		"deeps-kaskad-log-"+time.Now().Format("2006-01-02T150405")+".txt",
		[]application.FileFilter{{
			DisplayName: ktext("Text files (*.txt)", "Текстовые файлы (*.txt)"),
			Pattern:     "*.txt",
		}}, ".txt")
}

func (host *dashboardHost) pickConfTarget(name string) (string, error) {
	filename := "deeps-kaskad.conf"
	clean := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	if clean != "" {
		filename = clean + ".conf"
	}
	return host.pickSavePath(
		ktext("Export the device configuration", "Экспорт конфигурации устройства"),
		filename,
		[]application.FileFilter{{
			DisplayName: ktext("Configuration files (*.conf)", "Файлы конфигурации (*.conf)"),
			Pattern:     "*.conf",
		}}, ".conf")
}
