//go:build windows

package uiwails

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type deviceView struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Enabled   bool   `json:"enabled"`
	Internet  bool   `json:"internet"`
	Handshake int64  `json:"handshake"`
	RX        uint64 `json:"rx"`
	TX        uint64 `json:"tx"`
	Own       bool   `json:"own"`
}

type devicesView struct {
	SignedIn bool         `json:"signedIn"`
	Devices  []deviceView `json:"devices"`
	Error    string       `json:"error,omitempty"`
	// Changed is set by create/delete when the change succeeded, even if reloading failed.
	Changed bool `json:"changed,omitempty"`
}

// trafficView carries the 24-hour series for the device chart.
type trafficView struct {
	Upload   string         `json:"upload"`
	Download string         `json:"download"`
	Step     int            `json:"step"`
	Since    int64          `json:"since"`
	Now      int64          `json:"now"`
	Points   []trafficPoint `json:"points"`
}

type trafficPoint struct {
	TS int64  `json:"ts"`
	RX uint64 `json:"rx"`
	TX uint64 `json:"tx"`
}

func (host *dashboardHost) devicesSnapshot() devicesView {
	host.mu.Lock()
	defer host.mu.Unlock()
	view := devicesView{SignedIn: host.client != nil}
	if host.devicesErr != nil {
		view.Error = localizeProblem(host.devicesErr).Message
	} else if host.devicesRefreshErr != nil {
		view.Error = localizeProblem(host.devicesRefreshErr).Message
	}
	if host.client == nil {
		return view
	}
	ownID := host.settings.OwnConfig.ID
	for _, cfg := range host.account.Configs {
		view.Devices = append(view.Devices, deviceView{
			ID: cfg.ID, Name: cfg.Name, IP: cfg.IP, Enabled: cfg.Enabled, Internet: cfg.Internet,
			Handshake: cfg.Handshake, RX: cfg.RX, TX: cfg.TX, Own: cfg.ID == ownID,
		})
	}
	return view
}

// reloadAccountAfterDeviceChange reloads the account after a device change.
// It returns the fresh account when this request is still the current one.
func (host *dashboardHost) reloadAccountAfterDeviceChange(client *kaskad.Client, refreshFailed string) (kaskad.Account, error) {
	stale := errors.New(ktext("The account changed while the request was running. Refresh the device list.",
		"Аккаунт изменился во время запроса. Обновите список устройств."))
	host.mu.Lock()
	if host.client != client {
		host.mu.Unlock()
		return kaskad.Account{}, stale
	}
	// Any account fetch started before the device change may contain old rows.
	host.accountRevision++
	revision := host.accountRevision
	host.devicesErr = nil
	host.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	account, err := client.Me(ctx)
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.client != client || host.accountRevision != revision {
		return kaskad.Account{}, stale
	}
	if err != nil {
		if refreshFailed != "" {
			host.devicesRefreshErr = fmt.Errorf(refreshFailed, localizeProblem(err).Message)
		}
		return kaskad.Account{}, err
	}
	host.account = account
	host.devicesRefreshErr = nil
	return account, nil
}

func (host *dashboardHost) refreshAccountAfterDeviceChange(client *kaskad.Client, refreshFailed string) {
	_, _ = host.reloadAccountAfterDeviceChange(client, refreshFailed)
}

func deviceByID(configs []kaskad.Config, id int) (kaskad.Config, bool) {
	for _, config := range configs {
		if config.ID == id {
			return config, true
		}
	}
	return kaskad.Config{}, false
}

func hasNewDevice(before map[int]bool, configs []kaskad.Config) bool {
	for _, config := range configs {
		if config.ID > 0 && !before[config.ID] {
			return true
		}
	}
	return false
}

func (host *dashboardHost) handleDevicesList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, host.devicesSnapshot())
}

func (host *dashboardHost) hasDeviceLocked(id int) bool {
	return slices.ContainsFunc(host.account.Configs, func(config kaskad.Config) bool { return config.ID == id })
}

func (host *dashboardHost) handleDeviceExits(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	found := host.hasDeviceLocked(body.ID)
	host.mu.Unlock()
	if client == nil || body.ID <= 0 || !found {
		invalidRequest(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	exits, err := client.Exits(ctx, body.ID)
	if err != nil {
		http.Error(w, localizeProblem(err).Message, http.StatusBadGateway)
		return
	}
	writeJSON(w, dashboard.BuildExits(kaskad.NewExitDraft(exits), false))
}

func (host *dashboardHost) handleDeviceExitOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID       int   `json:"id"`
		Original []int `json:"original"`
		Order    []int `json:"order"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	switch {
	case client == nil || body.ID <= 0 || !host.hasDeviceLocked(body.ID):
		host.mu.Unlock()
		invalidRequest(w)
		return
	case host.busy != "":
		host.mu.Unlock()
		http.Error(w, ktext("Wait for the current operation to finish.", "Дождитесь завершения текущей операции."), http.StatusConflict)
		return
	case host.own.ID == body.ID && host.exits.Dirty():
		host.mu.Unlock()
		http.Error(w, ktext("Apply this PC's exit changes on Home first.",
			"Сначала примените изменения выходов этого ПК на главной."), http.StatusConflict)
		return
	}
	host.busy = "device-exits"
	host.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	exits, err := client.UpdateExitOrder(ctx, body.ID, body.Original, body.Order)
	host.mu.Lock()
	host.busy = ""
	if err == nil && host.client == client && host.own.ID == body.ID {
		host.exits = kaskad.NewExitDraft(exits)
		host.exitsLoaded = true
		host.exitsErr = nil
		host.exitOrderRevision++
	}
	host.mu.Unlock()
	switch {
	case errors.Is(err, kaskad.ErrInvalidExitOrder):
		invalidRequest(w)
	case errors.Is(err, kaskad.ErrExitOrderChanged):
		http.Error(w, ktext("The exit list or order changed on the panel. Reopen this editor to load it.",
			"Список или порядок выходов на панели изменился. Откройте редактор заново."), http.StatusConflict)
	case err != nil:
		http.Error(w, localizeProblem(err).Message, http.StatusBadGateway)
	default:
		writeState(w, host)
	}
}

func (host *dashboardHost) handleDevicesAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	host.mu.Unlock()
	if client == nil {
		writeJSON(w, devicesView{Error: ktext("Sign in with the panel account first.", "Сначала войдите с аккаунтом панели.")})
		return
	}
	// Use a fresh baseline so a device added by another session is not
	// mistaken for ours if the create response is lost.
	account, err := host.reloadAccountAfterDeviceChange(client, "")
	if err != nil {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	before := make(map[int]bool, len(account.Configs))
	for _, config := range account.Configs {
		if config.ID > 0 {
			before[config.ID] = true
		}
	}
	added, needRefresh := false, true
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err = client.CreateNamed(ctx, body.Name)
		cancel()
		if err == nil {
			added = true
			break
		}
		if !errors.Is(err, kaskad.ErrRequestResultUnknown) {
			break
		}
		// The create response was lost after the request may have reached the
		// panel. Reload the account before deciding whether to send it again.
		account, reloadErr := host.reloadAccountAfterDeviceChange(client, "")
		if reloadErr != nil {
			err = reloadErr
			break
		}
		if hasNewDevice(before, account.Configs) {
			added, err, needRefresh = true, nil, false
			break
		}
		// Fresh state confirms that no device was created; retry once.
	}
	if !added {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if needRefresh {
		host.refreshAccountAfterDeviceChange(client, ktext("Device added, but the list could not be refreshed: %s",
			"Устройство добавлено, но список не удалось обновить: %s"))
	}
	view := host.devicesSnapshot()
	view.Changed = true
	writeJSON(w, view)
}

func (host *dashboardHost) handleDevicesDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client, ownID := host.client, host.settings.OwnConfig.ID
	host.mu.Unlock()
	if client == nil || body.ID <= 0 || body.ID == ownID {
		writeJSON(w, host.devicesSnapshot())
		return
	}
	deleted, needRefresh := false, true
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = client.Delete(ctx, body.ID)
		cancel()
		if err == nil {
			deleted = true
			break
		}
		if !errors.Is(err, kaskad.ErrRequestResultUnknown) {
			break
		}
		account, reloadErr := host.reloadAccountAfterDeviceChange(client, "")
		if reloadErr != nil {
			err = reloadErr
			break
		}
		if _, exists := deviceByID(account.Configs, body.ID); !exists {
			deleted, err, needRefresh = true, nil, false
			break
		}
	}
	if !deleted {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if needRefresh {
		host.refreshAccountAfterDeviceChange(client, ktext("Device deleted, but the list could not be refreshed: %s",
			"Устройство удалено, но список не удалось обновить: %s"))
	}
	view := host.devicesSnapshot()
	view.Changed = true
	writeJSON(w, view)
}

func (host *dashboardHost) handleDevicesToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	before, found := deviceByID(host.account.Configs, body.ID)
	host.mu.Unlock()
	if client == nil || body.ID <= 0 {
		writeJSON(w, host.devicesSnapshot())
		return
	}
	toggled, needRefresh := false, true
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = client.Toggle(ctx, body.ID)
		cancel()
		if err == nil {
			toggled = true
			break
		}
		if !errors.Is(err, kaskad.ErrRequestResultUnknown) {
			break
		}
		// Reload before repeating a toggle: a lost response may hide a
		// successful switch, and a second toggle would switch it back.
		account, reloadErr := host.reloadAccountAfterDeviceChange(client, "")
		if reloadErr != nil {
			err = reloadErr
			break
		}
		if !found {
			needRefresh = false
			break
		}
		current, exists := deviceByID(account.Configs, body.ID)
		if !exists {
			needRefresh = false
			break
		}
		if current.Enabled != before.Enabled {
			toggled, err, needRefresh = true, nil, false
			break
		}
		// The state is unchanged, so the first toggle did not take effect;
		// retry once.
	}
	if !toggled {
		host.setDeviceError(client, err)
	} else if needRefresh {
		host.refreshAccountAfterDeviceChange(client, ktext("Device status changed, but the list could not be refreshed: %s",
			"Состояние устройства изменилось, но список не удалось обновить: %s"))
	}
	writeJSON(w, host.devicesSnapshot())
}

func (host *dashboardHost) handleDevicesTraffic(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	host.mu.Unlock()
	if client == nil || body.ID <= 0 {
		writeJSON(w, map[string]string{"error": ktext("Sign in with the panel account first.", "Сначала войдите с аккаунтом панели.")})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	traffic, err := client.Traffic(ctx, body.ID)
	if err != nil {
		writeJSON(w, map[string]string{"error": localizeProblem(err).Message})
		return
	}
	now := time.Now().Unix()
	view := trafficView{
		Step:   traffic.StepSeconds,
		Since:  now - 24*60*60,
		Now:    now,
		Points: make([]trafficPoint, 0, len(traffic.Points)),
	}
	var up, down uint64
	for _, point := range traffic.Points {
		up += point.RX
		down += point.TX
		view.Points = append(view.Points, trafficPoint{TS: point.TS, RX: point.RX, TX: point.TX})
	}
	view.Upload = dashboard.FormatBytes(up)
	view.Download = dashboard.FormatBytes(down)
	writeJSON(w, view)
}

// handleDevicesExport downloads a panel configuration and writes it where the
// user chooses. The panel audit records the download on its side.
func (host *dashboardHost) handleDevicesExport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	client := host.client
	name := ""
	for _, cfg := range host.account.Configs {
		if cfg.ID == body.ID {
			name = cfg.Name
			break
		}
	}
	host.mu.Unlock()
	if client == nil || body.ID <= 0 {
		host.setDeviceError(client, errors.New(ktext("Sign in with the panel account first.",
			"Сначала войдите с аккаунтом панели.")))
		writeJSON(w, host.devicesSnapshot())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	text, err := client.Download(ctx, body.ID)
	if err != nil {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	path, err := host.pickConfTarget(name)
	if err != nil {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if path == "" {
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		host.setDeviceError(client, err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	host.mu.Lock()
	if host.client == client {
		host.devicesErr = nil
	}
	host.mu.Unlock()
	writeJSON(w, host.devicesSnapshot())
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
	options := &application.SaveFileDialogOptions{
		Title:    ktext("Export the device configuration", "Экспорт конфигурации устройства"),
		Filename: filename,
		Filters: []application.FileFilter{{
			DisplayName: ktext("Configuration files (*.conf)", "Файлы конфигурации (*.conf)"),
			Pattern:     "*.conf",
		}},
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
	if !strings.HasSuffix(strings.ToLower(path), ".conf") {
		path += ".conf"
	}
	return path, nil
}

func (host *dashboardHost) setDeviceError(client *kaskad.Client, err error) {
	host.mu.Lock()
	if host.client == client {
		host.devicesErr = err
	}
	host.mu.Unlock()
}
