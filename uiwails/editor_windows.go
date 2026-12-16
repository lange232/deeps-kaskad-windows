//go:build windows

package uiwails

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"deepskaskad/windows/confedit"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	wgservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const tunnelEditorWindowName = "tunnel-editor"

// raiseApplicationWindow brings the window that currently accepts input to the
// foreground. The main window is disabled while the tunnel editor is open, so
// the tray and a second launch must raise the editor instead.
func raiseApplicationWindow(app *application.App, main *application.WebviewWindow) {
	if app != nil {
		if existing, ok := app.Window.GetByName(tunnelEditorWindowName); ok {
			raiseWindow(existing.(*application.WebviewWindow))
			return
		}
	}
	raiseWindow(main)
}

func (host *dashboardHost) handleAdvancedEditOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !host.isAdmin {
		writeProblem(w, errAdminRequired, http.StatusForbidden)
		return
	}
	if body.Name != "" && !conf.TunnelNameIsValid(body.Name) {
		invalidRequest(w)
		return
	}

	title := ktext("Create new tunnel", "Создать новый туннель")
	if body.Name != "" {
		title = ktext("Edit tunnel", "Редактирование туннеля") + " — " + body.Name
	}
	query := url.Values{"edit": {body.Name}, "language": {host.language()}}
	application.InvokeSync(func() {
		if existing, ok := host.app.Window.GetByName(tunnelEditorWindowName); ok {
			raiseWindow(existing.(*application.WebviewWindow))
			return
		}
		window := host.app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: tunnelEditorWindowName, Title: title, URL: "/?" + query.Encode(),
			Width: 760, Height: 680, MinWidth: 480, MinHeight: 420,
			BackgroundColour: application.NewRGB(0x16, 0x16, 0x16),
			InitialPosition:  application.WindowCentered,
			Windows:          application.WindowsWindow{Theme: application.Dark},
		})
		if parent := host.window(); parent != nil {
			window.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
				parent.SetEnabled(true)
			})
			parent.SetEnabled(false)
		}
	})
	w.WriteHeader(http.StatusNoContent)
}

type tunnelEditorView struct {
	Name               string   `json:"name"`
	PublicKey          string   `json:"publicKey"`
	Config             string   `json:"config"`
	BlockAvailable     bool     `json:"blockAvailable"`
	BlockChecked       bool     `json:"blockChecked"`
	Apps               []string `json:"apps"`
	VPNOnly            bool     `json:"vpnOnly"`
	AppRoutingDisabled bool     `json:"appRoutingDisabled"`
	VPNOnlyAvailable   bool     `json:"vpnOnlyAvailable"`
}

// editorAppRouting fills the application-routing fields shared by the
// existing and new-tunnel editor views.
func editorAppRouting(config conf.Config) (apps []string, vpnOnly, routingDisabled bool) {
	apps, vpnOnly = config.AppSelection()
	return apps, vpnOnly, config.AppRoutingDisabled
}

func writeProblem(w http.ResponseWriter, err error, status int) {
	http.Error(w, localizeProblem(err).Message, status)
}

func (host *dashboardHost) handleAdvancedEditLoad(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	settings := host.settings
	isAdmin := host.isAdmin
	host.mu.Unlock()
	if !isAdmin {
		writeProblem(w, errAdminRequired, http.StatusForbidden)
		return
	}

	if body.Name == "" {
		key, err := conf.NewPrivateKey()
		if err != nil {
			writeProblem(w, err, http.StatusInternalServerError)
			return
		}
		config := conf.Config{Interface: conf.Interface{PrivateKey: *key}}
		state := confedit.UntunneledBlockState(config)
		apps, vpnOnly, routingDisabled := editorAppRouting(config)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tunnelEditorView{
			PublicKey:          key.Public().String(),
			Config:             config.ToWgQuick(),
			BlockAvailable:     state != confedit.BlockUnknown,
			BlockChecked:       state == confedit.Blocking,
			Apps:               apps,
			VPNOnly:            vpnOnly,
			AppRoutingDisabled: routingDisabled,
			VPNOnlyAvailable:   vpnOnlyAvailable(),
		})
		return
	}

	if settings.OwnTunnelName != "" && strings.EqualFold(body.Name, settings.OwnTunnelName) {
		writeProblem(w, errors.New(ktext("The panel profile is edited on the dashboard.",
			"Профиль панели редактируется на панели управления.")), http.StatusBadRequest)
		return
	}
	tunnel := manager.Tunnel{Name: body.Name}
	stored, err := tunnel.StoredConfig()
	if err != nil {
		writeProblem(w, err, http.StatusBadRequest)
		return
	}
	state := confedit.UntunneledBlockState(stored)
	apps, vpnOnly, routingDisabled := editorAppRouting(stored)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(tunnelEditorView{
		Name:               stored.Name,
		PublicKey:          stored.Interface.PrivateKey.Public().String(),
		Config:             stored.ToWgQuick(),
		BlockAvailable:     state != confedit.BlockUnknown,
		BlockChecked:       state == confedit.Blocking,
		Apps:               apps,
		VPNOnly:            vpnOnly,
		AppRoutingDisabled: routingDisabled,
		VPNOnlyAvailable:   vpnOnlyAvailable(),
	})
}

// handleAdvancedAppsPick opens the same native multi-select dialog as the
// Applications page and returns the chosen executables. The editor keeps its
// draft until Save, so picking apps never writes a profile directly.
func (host *dashboardHost) handleAdvancedAppsPick(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VPNOnly            bool `json:"vpnOnly"`
		AppRoutingDisabled bool `json:"appRoutingDisabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	isAdmin := host.isAdmin
	host.mu.Unlock()
	if !isAdmin {
		writeProblem(w, errAdminRequired, http.StatusForbidden)
		return
	}
	// Match the native picker: exclusions cannot be added while another VPN
	// client's split-tunnel driver is installed.
	if !body.AppRoutingDisabled && !body.VPNOnly {
		if name := splitTunnelConflict(); name != "" {
			problem := splitTunnelConflictProblem(name)
			writeProblem(w, errors.New(problem.Message), http.StatusConflict)
			return
		}
	}
	window, _ := host.app.Window.GetByName(tunnelEditorWindowName)
	editor, _ := window.(*application.WebviewWindow)
	paths, err := host.pickExecutables(editor)
	if err != nil {
		writeProblem(w, err, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Apps []string `json:"apps"`
	}{Apps: paths})
}

func (host *dashboardHost) handleAdvancedEditSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name               string   `json:"name"`
		NewName            string   `json:"newName"`
		Config             string   `json:"config"`
		ExpectedKey        string   `json:"expectedKey"`
		BlockUntunneled    bool     `json:"blockUntunneled"`
		BlockTouched       bool     `json:"blockTouched"`
		Apps               []string `json:"apps"`
		VPNOnly            bool     `json:"vpnOnly"`
		AppRoutingDisabled bool     `json:"appRoutingDisabled"`
		ConfirmReconnect   bool     `json:"confirmReconnect"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	isAdmin := host.isAdmin
	host.mu.Unlock()
	if !isAdmin {
		writeProblem(w, errAdminRequired, http.StatusForbidden)
		return
	}

	newName := strings.TrimSpace(body.NewName)
	if newName == "" {
		writeProblem(w, errors.New(ktext("A name is required.", "Введите название.")), http.StatusBadRequest)
		return
	}
	if !conf.TunnelNameIsValid(newName) {
		writeProblem(w, fmt.Errorf(ktext("Tunnel name “%s” is invalid.", "Недопустимое название туннеля «%s»."), newName),
			http.StatusBadRequest)
		return
	}
	config, err := conf.FromWgQuick(body.Config, newName)
	if err != nil {
		writeProblem(w, err, http.StatusBadRequest)
		return
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errors.New(ktext("Wait for the current operation to finish.",
			"Дождитесь завершения текущей операции.")), http.StatusConflict)
		return
	}
	host.busy = "edit"
	settings := host.settings
	host.mu.Unlock()

	fail := func(err error, status int) {
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()
		writeProblem(w, err, status)
	}
	conflict := func() error {
		return fmt.Errorf(ktext("Another tunnel already exists with the name “%s”.",
			"Туннель с именем «%s» уже существует."), newName)
	}

	existing, err := manager.IPCClientTunnels()
	if err != nil {
		fail(err, http.StatusBadGateway)
		return
	}
	for _, tunnel := range existing {
		if strings.EqualFold(tunnel.Name, body.Name) {
			continue
		}
		if strings.EqualFold(tunnel.Name, newName) {
			fail(conflict(), http.StatusBadRequest)
			return
		}
	}

	if body.Name == "" {
		if body.BlockTouched {
			applyBlockChoice(config, body.BlockUntunneled)
		}
		if err := applyAppRouting(config, body.Apps, body.VPNOnly, body.AppRoutingDisabled); err != nil {
			fail(err, http.StatusBadRequest)
			return
		}
		if err := config.ValidateAppSelection(); err != nil {
			fail(err, http.StatusBadRequest)
			return
		}
		if _, err := manager.IPCClientImportNewTunnel(config); err != nil {
			if tunnels, listErr := manager.IPCClientTunnels(); listErr == nil && tunnelExists(tunnels, newName) {
				fail(conflict(), http.StatusBadRequest)
			} else {
				fail(err, http.StatusBadRequest)
			}
			return
		}
		host.finishTunnelEdit("", newName, "", dashboard.MessageInfo, ktext("Tunnel created.", "Туннель создан."))
		writeState(w, host)
		return
	}

	if settings.OwnTunnelName != "" && strings.EqualFold(body.Name, settings.OwnTunnelName) {
		fail(errors.New(ktext("The panel profile is edited on the dashboard.",
			"Профиль панели редактируется на панели управления.")), http.StatusBadRequest)
		return
	}
	tunnel := manager.Tunnel{Name: body.Name}
	stored, err := tunnel.StoredConfig()
	if err != nil {
		fail(err, http.StatusBadRequest)
		return
	}
	currentKey := stored.Interface.PrivateKey.Public().String()
	if body.ExpectedKey != "" && body.ExpectedKey != currentKey {
		fail(manager.ErrProfileIdentity, http.StatusConflict)
		return
	}
	// Keep the local routing choices, exactly like the native edit dialog.
	config.DisabledApps = append([]string(nil), stored.DisabledApps...)
	config.SharedSubnets = append([]string(nil), stored.SharedSubnets...)
	config.LocalSharedSubnets = append([]string(nil), stored.LocalSharedSubnets...)
	if err := applyAppRouting(config, body.Apps, body.VPNOnly, body.AppRoutingDisabled); err != nil {
		fail(err, http.StatusBadRequest)
		return
	}
	config.PruneDisabledApps()
	if body.BlockTouched {
		applyBlockChoice(config, body.BlockUntunneled)
	}
	if err := config.ValidateAppSelection(); err != nil {
		fail(err, http.StatusBadRequest)
		return
	}

	// The manager forbids changing the private key when an expected key is
	// supplied. The identity was verified above against the key the editor
	// loaded, so a local profile may still replace its key like the native
	// Advanced editor; panel profiles are not editable here.
	replaceKey := currentKey
	if config.Interface.PrivateKey != stored.Interface.PrivateKey {
		replaceKey = ""
	}
	tunnelState, err := tunnel.State()
	if err != nil {
		fail(err, http.StatusBadRequest)
		return
	}
	if tunnelState == manager.TunnelStarted && !body.ConfirmReconnect {
		w.Header().Set("X-Kaskad-Confirm", "reconnect")
		fail(errors.New(ktext(
			"The VPN is connected. Saving this tunnel will reconnect it and interrupt current connections. Continue?",
			"VPN подключён. Сохранение переподключит его и оборвёт текущие соединения. Продолжить?")),
			http.StatusConflict)
		return
	}
	if tunnelState != manager.TunnelStarted && tunnelState != manager.TunnelStopped {
		fail(manager.ErrTunnelChanging, http.StatusConflict)
		return
	}
	saved, _, err := tunnel.ReplaceConfig(replaceKey, config)
	if !saved {
		if err != nil {
			if !strings.EqualFold(body.Name, newName) {
				if tunnels, listErr := manager.IPCClientTunnels(); listErr == nil && tunnelExists(tunnels, newName) {
					fail(conflict(), http.StatusBadRequest)
					return
				}
			}
			fail(err, http.StatusBadRequest)
			return
		}
		fail(errors.New(ktext("The tunnel was not saved.", "Туннель не сохранён.")), http.StatusBadRequest)
		return
	}
	savedName := newName
	if strings.EqualFold(body.Name, newName) {
		// The manager keeps the canonical existing name for a case-only edit.
		savedName = body.Name
	}
	savedKey := config.Interface.PrivateKey.Public().String()
	if err != nil {
		message := fmt.Sprintf(ktext("The profile was saved, but the VPN did not reconnect: %v",
			"Профиль сохранён, но VPN не переподключился: %v"), localizeProblem(err).Message)
		host.finishTunnelEdit(body.Name, savedName, savedKey, dashboard.MessageWarning, message)
		writeState(w, host)
		return
	}
	host.finishTunnelEdit(body.Name, savedName, savedKey, dashboard.MessageInfo, ktext("Tunnel saved.", "Туннель сохранён."))
	writeState(w, host)
}

// applyAppRouting stores the editor's application selection. Individual app
// switches stay on the Dashboard, exactly like the native editor.
func applyAppRouting(config *conf.Config, apps []string, vpnOnly, routingDisabled bool) error {
	if vpnOnly && !vpnOnlyAvailable() {
		return wgservices.ErrorAppVPNDriver
	}
	config.AppRoutingDisabled = routingDisabled
	config.SetAppSelection(apps, vpnOnly)
	return nil
}

// applyBlockChoice applies the editor's kill-switch only when the parsed
// configuration can express it; otherwise the text itself wins.
func applyBlockChoice(config *conf.Config, block bool) {
	state := confedit.UntunneledBlockState(*config)
	if state == confedit.BlockUnknown {
		return
	}
	if (state == confedit.Blocking) != block {
		confedit.SetUntunneledBlock(config, block)
	}
}

// finishTunnelEdit reports the saved profile and refreshes the page. When an
// existing local tunnel was edited, remember its new name and key if it is the
// selected manual primary tunnel; the panel profile binding is never changed
// here.
func (host *dashboardHost) finishTunnelEdit(oldName, savedName, savedKey, kind, message string) {
	host.mu.Lock()
	host.busy = ""
	host.advancedDetails = nil
	host.advancedNotice = &dashboard.Message{Kind: kind, Message: message}
	host.problems = nil
	if kind == dashboard.MessageWarning {
		host.problems = []dashboard.Problem{{Kind: dashboard.KindTunnel, Message: message}}
	}
	host.invalidateTunnelKeysLocked()
	if oldName != "" && savedName != "" && savedKey != "" &&
		host.settings.MainTunnelName != "" &&
		strings.EqualFold(host.settings.MainTunnelName, oldName) &&
		!(host.settings.OwnTunnelName != "" && strings.EqualFold(oldName, host.settings.OwnTunnelName)) {
		updated := host.settings
		if updated.MainTunnelName != savedName || updated.MainTunnelKey != savedKey {
			updated.MainTunnelName, updated.MainTunnelKey = savedName, savedKey
			if err := updated.Save(); err != nil {
				warning := fmt.Sprintf(
					ktext("The tunnel was saved, but the main tunnel selection could not be stored: %v",
						"Туннель сохранён, но выбор основного туннеля сохранить не удалось: %v"), err)
				host.advancedNotice = &dashboard.Message{Kind: dashboard.MessageWarning, Message: warning}
				host.problems = []dashboard.Problem{{Kind: dashboard.KindTunnel, Message: warning}}
			} else {
				host.settings = updated
			}
		}
	}
	host.mu.Unlock()
	host.refreshLocal()
	host.requestPanelRefresh()
}
