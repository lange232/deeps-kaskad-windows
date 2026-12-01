//go:build windows

package uiwails

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"deepskaskad/windows/installer/app-vpn-driver"
	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/ringlogger"
	"deepskaskad/windows/tunnelfiles"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// confirm shows a native modal question dialog and reports the choice. The
// call blocks until the user answers, like walk.MsgBox in the native client.
func (host *dashboardHost) confirm(title, message, yesLabel, noLabel string) bool {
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

func (host *dashboardHost) setAdvancedNotice(kind, message string) {
	host.mu.Lock()
	host.advancedNotice = &dashboard.Message{Kind: kind, Message: message}
	host.mu.Unlock()
}

func (host *dashboardHost) handleAdvancedSelect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	found := tunnelExists(host.tunnels, body.Name)
	if found {
		host.advancedSelected = body.Name
		host.advancedNotice = nil
	}
	host.mu.Unlock()
	if !found {
		invalidRequest(w)
		return
	}
	host.loadAdvancedDetails()
	go host.refreshLocal()
	writeState(w, host)
}

// loadAdvancedDetails reads the selected profile so the response already
// carries its details instead of leaving an empty card until the next poll.
func (host *dashboardHost) loadAdvancedDetails() {
	host.mu.Lock()
	name := host.advancedSelected
	settings := host.settings
	isAdmin := host.isAdmin
	host.mu.Unlock()
	if name == "" {
		return
	}

	tunnel := manager.Tunnel{Name: name}
	state, _ := tunnel.State()
	stored, err := tunnel.StoredConfig()
	if err != nil {
		return
	}
	live := stored
	if runtimeConfig, runtimeErr := tunnel.RuntimeConfig(); runtimeErr == nil {
		live = runtimeConfig
	}
	details := tunnelDetails(name, state, stored, live, settings, isAdmin)

	host.mu.Lock()
	if host.advancedSelected == name {
		host.advancedDetails = details
	}
	host.mu.Unlock()
}

func (host *dashboardHost) handleAdvancedTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	start := body.Action == "start"
	if !start && body.Action != "stop" {
		invalidRequest(w)
		return
	}

	host.mu.Lock()
	host.advancedNotice = nil
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !tunnelExists(host.tunnels, body.Name) {
		host.mu.Unlock()
		invalidRequest(w)
		return
	}
	tunnel := manager.Tunnel{Name: body.Name}
	host.busy = "tunnel"
	host.mu.Unlock()

	go func() {
		err := tunnel.SetRunningForKey("", start)
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()

		host.refreshLocal()
		if err != nil {
			host.setProblem(localizeProblem(err))
		}
	}()
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	host.advancedNotice = nil
	if host.busy != "" || !host.isAdmin {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	own := host.settings.OwnTunnelName != "" && strings.EqualFold(body.Name, host.settings.OwnTunnelName)
	if own || !tunnelExists(host.tunnels, body.Name) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.mu.Unlock()

	if !host.confirm(
		fmt.Sprintf(ktext("Delete tunnel “%s”", "Удалить туннель «%s»"), body.Name),
		fmt.Sprintf(ktext("Are you sure you would like to delete tunnel “%s”? You cannot undo this action.",
			"Удалить туннель «%s»? Это действие нельзя отменить."), body.Name),
		ktext("Delete", "Удалить"), ktext("Cancel", "Отмена")) {
		writeState(w, host)
		return
	}

	host.mu.Lock()
	if host.busy != "" || !tunnelExists(host.tunnels, body.Name) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	tunnel := manager.Tunnel{Name: body.Name}
	if host.advancedSelected != "" && strings.EqualFold(host.advancedSelected, body.Name) {
		host.advancedSelected = ""
		host.advancedDetails = nil
	}
	host.busy = "delete"
	host.mu.Unlock()

	go func() {
		err := tunnel.Delete()
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()

		host.refreshLocal()
		if err != nil {
			host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
				ktext("Unable to delete the tunnel: %v", "Не удалось удалить туннель: %v"), err))
			host.setProblem(localizeProblem(err))
		}
	}()
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedImport(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	host.advancedNotice = nil
	if !host.isAdmin || host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.mu.Unlock()

	paths, err := host.pickConfigFiles()
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		writeState(w, host)
		return
	}
	if len(paths) == 0 {
		writeState(w, host)
		return
	}

	configs, readErr := tunnelfiles.Read(paths)
	if readErr != nil || configs == nil {
		if readErr == nil {
			readErr = errors.New(ktext("no configuration files were found", "не найдено ни одного файла конфигурации"))
		}
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Could not import the selected configuration: %v", "Не удалось импортировать выбранную конфигурацию: %v"), readErr))
		writeState(w, host)
		return
	}

	// Create in reverse order so that the alphabetically first profile ends
	// up selected, matching the native import flow.
	sort.Slice(configs, func(i, j int) bool {
		return conf.TunnelNameIsLess(configs[j].Name, configs[i].Name)
	})

	existing, listErr := manager.IPCClientTunnels()
	if listErr != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, localizeProblem(listErr).Message)
		writeState(w, host)
		return
	}
	used := make(map[string]bool, len(existing))
	for _, tunnel := range existing {
		used[strings.ToLower(tunnel.Name)] = true
	}

	imported := 0
	firstImported := ""
	var lastErr error
	for _, file := range configs {
		if used[strings.ToLower(file.Name)] {
			lastErr = fmt.Errorf(ktext("another tunnel already exists with the name “%s”",
				"туннель с именем «%s» уже существует"), file.Name)
			continue
		}
		config, err := conf.FromWgQuickWithUnknownEncoding(file.Text, file.Name)
		if err != nil {
			lastErr = err
			continue
		}
		if _, err := manager.IPCClientNewTunnel(config); err != nil {
			lastErr = err
			continue
		}
		used[strings.ToLower(file.Name)] = true
		imported++
		if firstImported == "" || conf.TunnelNameIsLess(file.Name, firstImported) {
			firstImported = file.Name
		}
	}

	total := len(configs)
	switch {
	case total == 1 && imported != total:
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Unable to import the configuration: %v", "Не удалось импортировать конфигурацию: %v"), lastErr))
	case imported == total:
		host.setAdvancedNotice(dashboard.MessageInfo, fmt.Sprintf(
			ktext("Imported %d tunnels.", "Импортировано туннелей: %d."), imported))
	default:
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Imported %d of %d tunnels: %v", "Импортировано %d из %d туннелей: %v"), imported, total, lastErr))
	}
	if firstImported != "" {
		host.mu.Lock()
		host.advancedSelected = firstImported
		host.advancedDetails = nil
		host.mu.Unlock()
	}
	host.refreshLocal()
	host.loadAdvancedDetails()
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedExport(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	host.advancedNotice = nil
	if !host.isAdmin || host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.mu.Unlock()

	path, err := host.pickZipTarget()
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		writeState(w, host)
		return
	}
	if path == "" {
		writeState(w, host)
		return
	}

	tunnels, listErr := manager.IPCClientTunnels()
	if listErr != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, localizeProblem(listErr).Message)
		writeState(w, host)
		return
	}
	entries := make([]tunnelfiles.Entry, 0, len(tunnels))
	for _, tunnel := range tunnels {
		config, err := tunnel.StoredConfig()
		if err != nil {
			host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
				ktext("Unable to export the tunnels: %v", "Не удалось экспортировать туннели: %v"), err))
			writeState(w, host)
			return
		}
		entries = append(entries, tunnelfiles.Entry{Name: tunnel.Name, Text: config.ToWgQuick()})
	}

	file, err := os.Create(path)
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Unable to write the archive: %v", "Не удалось записать архив: %v"), err))
		writeState(w, host)
		return
	}
	err = tunnelfiles.WriteZip(file, entries)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Unable to write the archive: %v", "Не удалось записать архив: %v"), err))
	} else {
		host.setAdvancedNotice(dashboard.MessageInfo, fmt.Sprintf(
			ktext("Exported %d tunnels.", "Экспортировано туннелей: %d."), len(entries)))
	}
	writeState(w, host)
}

func (host *dashboardHost) handleLog(w http.ResponseWriter, r *http.Request) {
	cursor := ringlogger.CursorAll
	if raw := r.URL.Query().Get("cursor"); raw != "" && raw != "all" {
		if value, err := strconv.ParseUint(raw, 10, 32); err == nil {
			cursor = uint32(value)
		}
	}

	payload := struct {
		Cursor uint32              `json:"cursor"`
		Lines  []dashboard.LogLine `json:"lines"`
	}{Lines: []dashboard.LogLine{}}
	if ringlogger.Global != nil {
		items, next := ringlogger.Global.FollowFromCursor(cursor)
		payload.Cursor = next
		for _, item := range items {
			payload.Lines = append(payload.Lines, dashboard.LogLine{
				Time: item.Stamp.Format("15:04:05"),
				Text: item.Line,
			})
		}
		payload.Lines = dashboard.TailLog(payload.Lines, 800)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func (host *dashboardHost) handleLogCopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Text != "" && host.app != nil {
		host.app.Clipboard.SetText(body.Text)
	}
	writeState(w, host)
}

func (host *dashboardHost) handleLogSave(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	path, err := host.pickLogTarget()
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		writeState(w, host)
		return
	}
	if path == "" {
		writeState(w, host)
		return
	}
	if ringlogger.Global == nil {
		host.setAdvancedNotice(dashboard.MessageWarning,
			ktext("The log is not available.", "Журнал недоступен."))
		writeState(w, host)
		return
	}

	file, err := os.Create(path)
	if err == nil {
		_, err = ringlogger.Global.WriteTo(file)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Unable to save the log: %v", "Не удалось сохранить журнал: %v"), err))
	} else {
		host.setAdvancedNotice(dashboard.MessageInfo,
			ktext("The log has been saved.", "Журнал сохранён."))
	}
	writeState(w, host)
}

// handleRouteIcon serves a panel preset icon from the shared cache. The native
// interface downloads and rasterizes the same artwork through
// Client.PresetIconPath.
func (host *dashboardHost) handleRouteIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	host.mu.Lock()
	client := host.client
	presets := slices.Clone(host.catalog.Presets)
	host.mu.Unlock()
	if client == nil || id == "" {
		http.NotFound(w, r)
		return
	}
	var preset *kaskad.RoutePreset
	for index := range presets {
		if presets[index].ID == id {
			copy := presets[index]
			preset = &copy
			break
		}
	}
	if preset == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	file, err := client.PresetIconPath(ctx, *preset)
	if err != nil || file == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, file)
}

func (host *dashboardHost) handleDriverRefresh(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	host.driverChecked = time.Time{}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleDriverSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enable bool `json:"enable"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	host.advancedNotice = nil
	if host.busy != "" || !host.isAdmin {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.mu.Unlock()

	title := ktext("Configure test driver", "Настроить тестовый драйвер")
	message := ktext(
		"Install the DEEPS KASKAD test certificate into the computer’s trusted stores and enable Windows test mode?\n\nTest mode lowers protection by allowing Windows to load test-signed drivers. If it is enabled now, restart Windows manually.",
		"Установить тестовый сертификат DEEPS KASKAD в доверенные хранилища компьютера и включить тестовый режим Windows?\n\nТестовый режим снижает защиту: Windows сможет загружать драйверы с тестовой подписью. Если режим будет включён сейчас, перезагрузите Windows вручную.")
	if !body.Enable {
		title = ktext("Undo test driver setup", "Отменить настройку тестового драйвера")
		message = ktext(
			"Remove the DEEPS KASKAD test certificate and disable Windows test mode?\n\nThis is a system-wide setting. After the change, the experimental VPN mode and other test-signed drivers may stop working. If a restart is required, restart Windows manually.",
			"Удалить тестовый сертификат DEEPS KASKAD и выключить тестовый режим Windows?\n\nЭта настройка действует на всю систему. После изменения экспериментальный режим VPN и другие драйверы с тестовой подписью могут перестать работать. Если потребуется перезагрузка, выполните её вручную.")
	}
	if !host.confirm(title, message, ktext("Continue", "Продолжить"), ktext("Cancel", "Отмена")) {
		writeState(w, host)
		return
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.busy = "driver"
	host.mu.Unlock()

	go func() {
		restart, err := manager.IPCClientTestDriverSetup(body.Enable)
		host.mu.Lock()
		host.busy = ""
		host.driverChecked = time.Time{}
		if restart {
			host.driverEnablePending = body.Enable
			host.driverDisablePending = !body.Enable
		}
		host.mu.Unlock()

		switch {
		case errors.Is(err, appvpndriver.ErrSecureBoot):
			host.setAdvancedNotice(dashboard.MessageWarning,
				ktext("Secure Boot blocks Windows test mode.", "Безопасная загрузка (Secure Boot) блокирует тестовый режим Windows."))
		case errors.Is(err, windows.ERROR_TIME_SKEW):
			host.setAdvancedNotice(dashboard.MessageWarning,
				ktext("The test certificate is not valid on the current system date.",
					"Тестовый сертификат недействителен на текущую системную дату."))
		case err != nil:
			host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		}
	}()
	writeState(w, host)
}

// setProblem replaces the dashboard-level problem banner.
func (host *dashboardHost) setProblem(problem dashboard.Problem) {
	host.mu.Lock()
	host.problems = []dashboard.Problem{problem}
	host.mu.Unlock()
}

func (host *dashboardHost) pickConfigFiles() ([]string, error) {
	dialog := host.app.Dialog.OpenFile()
	dialog.SetTitle(ktext("Import tunnel(s) from file", "Импорт туннелей из файла"))
	dialog.AddFilter(ktext("Configuration files (*.zip, *.conf)", "Файлы конфигурации (*.zip, *.conf)"), "*.zip;*.conf")
	dialog.AddFilter(ktext("All files (*.*)", "Все файлы (*.*)"), "*.*")
	dialog.CanChooseFiles(true)
	dialog.CanChooseDirectories(false)
	if window := host.window(); window != nil {
		dialog.AttachToWindow(window)
	}
	return dialog.PromptForMultipleSelection()
}

func (host *dashboardHost) pickZipTarget() (string, error) {
	options := &application.SaveFileDialogOptions{
		Title:    ktext("Export tunnels to zip", "Экспорт туннелей в zip"),
		Filename: "deeps-kaskad-tunnels.zip",
		Filters: []application.FileFilter{{
			DisplayName: ktext("Configuration ZIP files (*.zip)", "Архивы конфигураций (*.zip)"),
			Pattern:     "*.zip",
		}},
	}
	if window := host.window(); window != nil {
		options.Window = window
	}
	dialog := host.app.Dialog.SaveFileWithOptions(options)
	path, err := dialog.PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".zip") {
		path += ".zip"
	}
	return path, nil
}

func (host *dashboardHost) pickLogTarget() (string, error) {
	options := &application.SaveFileDialogOptions{
		Title:    ktext("Export log to file", "Экспорт журнала в файл"),
		Filename: "deeps-kaskad-log-" + time.Now().Format("2006-01-02T150405") + ".txt",
		Filters: []application.FileFilter{{
			DisplayName: ktext("Text files (*.txt)", "Текстовые файлы (*.txt)"),
			Pattern:     "*.txt",
		}},
	}
	if window := host.window(); window != nil {
		options.Window = window
	}
	dialog := host.app.Dialog.SaveFileWithOptions(options)
	path, err := dialog.PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".txt") {
		path += ".txt"
	}
	return path, nil
}
