//go:build windows

package uiwails

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/tunnelfiles"
	"deepskaskad/windows/uiwails/dashboard"
	"deepskaskad/windows/vpnlink"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

func (host *dashboardHost) handleAdvancedDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Confirm bool   `json:"confirm"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	if !host.requireAdmin(w) {
		return
	}
	host.mu.Lock()
	host.advancedNotice = nil
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	own := host.settings.OwnTunnelName != "" && strings.EqualFold(body.Name, host.settings.OwnTunnelName)
	if own {
		host.mu.Unlock()
		writeProblem(w, errors.New(ktext("The panel profile cannot be deleted here.",
			"Профиль панели нельзя удалить здесь.")), http.StatusBadRequest)
		return
	}
	if !tunnelExists(host.tunnels, body.Name) {
		host.mu.Unlock()
		writeProblem(w, errors.New(ktext("The tunnel was not found. Refresh the list.",
			"Туннель не найден. Обновите список.")), http.StatusNotFound)
		return
	}
	// The client window asks for confirmation; a request without it must not
	// delete anything.
	if !body.Confirm {
		host.mu.Unlock()
		writeProblem(w, errors.New(ktext("Confirm the deletion in the client window.",
			"Подтвердите удаление в окне клиента.")), http.StatusBadRequest)
		return
	}
	tunnel := manager.Tunnel{Name: body.Name}
	host.busy = opDelete
	host.mu.Unlock()

	err := tunnel.Delete()
	host.mu.Lock()
	host.busy = ""
	if err == nil {
		host.invalidateTunnelKeysLocked()
	}
	host.mu.Unlock()
	host.refreshLocal()
	if err != nil {
		writeProblem(w, fmt.Errorf(ktext("Unable to delete the tunnel: %v",
			"Не удалось удалить туннель: %v"), localizeProblem(err).Message), http.StatusInternalServerError)
		return
	}
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedImport(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	if !host.requireAdmin(w) {
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	host.advancedNotice = nil
	host.busy = opImport
	host.mu.Unlock()

	fail := func(kind, message string) {
		host.mu.Lock()
		host.busy = ""
		host.advancedNotice = &dashboard.Message{Kind: kind, Message: message}
		host.mu.Unlock()
		writeState(w, host)
	}
	cancel := func() {
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()
		writeState(w, host)
	}

	paths, err := host.pickConfigFiles()
	if err != nil {
		fail(dashboard.MessageWarning, err.Error())
		return
	}
	if len(paths) == 0 {
		cancel()
		return
	}

	configs, readErr := tunnelfiles.Read(paths)
	if readErr != nil || configs == nil {
		if readErr == nil {
			readErr = errors.New(ktext("no configuration files were found", "не найдено ни одного файла конфигурации"))
		}
		fail(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Could not import the selected configuration: %v", "Не удалось импортировать выбранную конфигурацию: %v"), readErr))
		return
	}

	// Create in reverse order so that the alphabetically first profile ends
	// up selected, matching the native import flow.
	sort.Slice(configs, func(i, j int) bool {
		return conf.TunnelNameIsLess(configs[j].Name, configs[i].Name)
	})

	existing, listErr := manager.IPCClientTunnels()
	if listErr != nil {
		fail(dashboard.MessageWarning, localizeProblem(listErr).Message)
		return
	}
	used := make(map[string]bool, len(existing))
	for _, tunnel := range existing {
		used[strings.ToLower(tunnel.Name)] = true
	}

	imported := 0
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
		if _, err := manager.IPCClientImportNewTunnel(config); err != nil {
			lastErr = err
			continue
		}
		used[strings.ToLower(file.Name)] = true
		imported++
	}

	total := len(configs)
	kind, message := dashboard.MessageWarning, ""
	switch {
	case total == 1 && imported != total:
		message = fmt.Sprintf(
			ktext("Unable to import the configuration: %v", "Не удалось импортировать конфигурацию: %v"), lastErr)
	case imported == total:
		kind = dashboard.MessageInfo
		message = fmt.Sprintf(
			ktext("Imported %d tunnels.", "Импортировано туннелей: %d."), imported)
	default:
		message = fmt.Sprintf(
			ktext("Imported %d of %d tunnels: %v", "Импортировано %d из %d туннелей: %v"), imported, total, lastErr)
	}
	host.mu.Lock()
	host.busy = ""
	host.advancedNotice = &dashboard.Message{Kind: kind, Message: message}
	if imported > 0 {
		host.invalidateTunnelKeysLocked()
	}
	host.mu.Unlock()
	host.refreshLocal()
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedImportLink(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Link string `json:"link"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !host.requireAdmin(w) {
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	host.advancedNotice = nil
	host.busy = opImportLink
	host.mu.Unlock()

	clearBusy := func() {
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()
	}

	result, err := vpnlink.Parse(body.Link)
	if err != nil {
		clearBusy()
		host.writeImportLinkProblem(w, err)
		return
	}

	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		clearBusy()
		writeProblem(w, err, http.StatusBadGateway)
		return
	}
	used := make(map[string]bool, len(tunnels))
	for _, tunnel := range tunnels {
		used[strings.ToLower(tunnel.Name)] = true
	}
	name := vpnlink.SuggestName(result.Name, func(candidate string) bool {
		return used[strings.ToLower(candidate)]
	})

	config, err := conf.FromWgQuickWithUnknownEncoding(result.Config, name)
	if err != nil {
		clearBusy()
		writeProblem(w, fmt.Errorf(ktext("The AmneziaWG configuration is invalid: %v",
			"Конфигурация AmneziaWG некорректна: %v"), err), http.StatusBadRequest)
		return
	}

	// Profiles are created without overwrite. If another session takes the
	// chosen name between the listing and the create call, pick the next
	// available suffix and try again.
	const maxImportAttempts = 5
	createdName := ""
	for attempt := 0; ; attempt++ {
		if _, createErr := manager.IPCClientImportNewTunnel(config); createErr != nil {
			tunnels, listErr := manager.IPCClientTunnels()
			if listErr != nil || attempt >= maxImportAttempts-1 || !tunnelExists(tunnels, name) {
				clearBusy()
				writeProblem(w, createErr, http.StatusBadGateway)
				return
			}
			used = make(map[string]bool, len(tunnels))
			for _, tunnel := range tunnels {
				used[strings.ToLower(tunnel.Name)] = true
			}
			name = vpnlink.SuggestName(result.Name, func(candidate string) bool {
				return used[strings.ToLower(candidate)]
			})
			parsed, parseErr := conf.FromWgQuickWithUnknownEncoding(result.Config, name)
			if parseErr != nil {
				clearBusy()
				writeProblem(w, fmt.Errorf(ktext("The AmneziaWG configuration is invalid: %v",
					"Конфигурация AmneziaWG некорректна: %v"), parseErr), http.StatusBadRequest)
				return
			}
			config = parsed
			continue
		}
		createdName = name
		break
	}
	host.mu.Lock()
	host.busy = ""
	host.advancedNotice = &dashboard.Message{Kind: dashboard.MessageInfo, Message: fmt.Sprintf(
		ktext("Imported the tunnel “%s”.", "Импортирован туннель «%s»."), createdName)}
	host.invalidateTunnelKeysLocked()
	host.mu.Unlock()
	host.refreshLocal()
	writeState(w, host)
}

// writeImportLinkProblem explains a failed vpn:// import in the interface
// language instead of leaking the parser's wording.
func (host *dashboardHost) writeImportLinkProblem(w http.ResponseWriter, err error) {
	var failure *vpnlink.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case vpnlink.KindTooLarge:
			writeProblem(w, errors.New(ktext("The vpn:// link is too large.",
				"Ссылка vpn:// слишком большая.")), http.StatusBadRequest)
			return
		case vpnlink.KindNoAmneziaWG:
			found := strings.Join(failure.Protocols, ", ")
			if found == "" {
				found = ktext("none", "нет")
			}
			writeProblem(w, fmt.Errorf(ktext("The link has no AmneziaWG configuration. Found: %s",
				"В ссылке нет конфигурации AmneziaWG. Найдены: %s"), found), http.StatusBadRequest)
			return
		case vpnlink.KindNoConfig:
			writeProblem(w, errors.New(ktext("The AmneziaWG container has no configuration.",
				"В контейнере AmneziaWG нет конфигурации.")), http.StatusBadRequest)
			return
		}
	}
	writeProblem(w, errors.New(ktext("The vpn:// link is damaged.", "Ссылка vpn:// повреждена.")),
		http.StatusBadRequest)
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
