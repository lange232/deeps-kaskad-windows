//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"os"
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
}

// trafficView carries the 24-hour series for the device chart.
type trafficView struct {
	Upload   string         `json:"upload"`
	Download string         `json:"download"`
	Step     int            `json:"step"`
	Since    int64          `json:"since"`
	Now      int64          `json:"now"`
	Points   []trafficPoint `json:"points"`
	Error    string         `json:"error,omitempty"`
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
		view.Error = host.devicesErr.Error()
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

func (host *dashboardHost) refreshAccount() error {
	host.mu.Lock()
	client := host.client
	host.mu.Unlock()
	if client == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	account, err := client.Me(ctx)
	if err != nil {
		return err
	}
	host.mu.Lock()
	host.account = account
	host.devicesErr = nil
	host.mu.Unlock()
	return nil
}

func (host *dashboardHost) handleDevicesList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, host.devicesSnapshot())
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
		writeJSON(w, devicesView{Error: "not signed in"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := client.CreateNamed(ctx, body.Name); err != nil {
		host.setDeviceError(err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if err := host.refreshAccount(); err != nil {
		host.setDeviceError(err)
	}
	writeJSON(w, host.devicesSnapshot())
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.Delete(ctx, body.ID); err != nil {
		host.setDeviceError(err)
	} else if err := host.refreshAccount(); err != nil {
		host.setDeviceError(err)
	}
	writeJSON(w, host.devicesSnapshot())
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
	host.mu.Unlock()
	if client == nil || body.ID <= 0 {
		writeJSON(w, host.devicesSnapshot())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.Toggle(ctx, body.ID); err != nil {
		host.setDeviceError(err)
	} else if err := host.refreshAccount(); err != nil {
		host.setDeviceError(err)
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
		writeJSON(w, trafficView{Points: []trafficPoint{}, Error: "not signed in"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, trafficSeries(ctx, client, body.ID))
}

// handlePrimaryTraffic serves the 24-hour series of this PC's panel profile.
func (host *dashboardHost) handlePrimaryTraffic(w http.ResponseWriter, r *http.Request) {
	host.mu.Lock()
	client := host.client
	id := host.settings.OwnConfig.ID
	host.mu.Unlock()
	if client == nil || id <= 0 {
		writeJSON(w, trafficView{Points: []trafficPoint{}, Error: "not signed in"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, trafficSeries(ctx, client, id))
}

func trafficSeries(ctx context.Context, client *kaskad.Client, id int) trafficView {
	now := time.Now().Unix()
	view := trafficView{Since: now - 24*60*60, Now: now, Points: []trafficPoint{}}
	traffic, err := client.Traffic(ctx, id)
	if err != nil {
		view.Error = err.Error()
		return view
	}
	view.Step = traffic.StepSeconds
	var up, down uint64
	for _, point := range traffic.Points {
		up += point.RX
		down += point.TX
		view.Points = append(view.Points, trafficPoint{TS: point.TS, RX: point.RX, TX: point.TX})
	}
	view.Upload = dashboard.FormatBytes(up)
	view.Download = dashboard.FormatBytes(down)
	return view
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
		host.setDeviceError(errors.New(ktext("Sign in with the panel account first.",
			"Сначала войдите с аккаунтом панели.")))
		writeJSON(w, host.devicesSnapshot())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	text, err := client.Download(ctx, body.ID)
	if err != nil {
		host.setDeviceError(err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	path, err := host.pickConfTarget(name)
	if err != nil {
		host.setDeviceError(err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if path == "" {
		writeJSON(w, host.devicesSnapshot())
		return
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		host.setDeviceError(err)
		writeJSON(w, host.devicesSnapshot())
		return
	}
	host.mu.Lock()
	host.devicesErr = nil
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
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".conf") {
		path += ".conf"
	}
	return path, nil
}

func (host *dashboardHost) setDeviceError(err error) {
	host.mu.Lock()
	host.devicesErr = err
	host.mu.Unlock()
}
