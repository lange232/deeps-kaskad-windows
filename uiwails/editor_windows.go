//go:build windows

package uiwails

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

type tunnelEditorView struct {
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
	Config    string `json:"config"`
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
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tunnelEditorView{
			PublicKey: key.Public().String(),
			Config:    config.ToWgQuick(),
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(tunnelEditorView{
		Name:      stored.Name,
		PublicKey: stored.Interface.PrivateKey.Public().String(),
		Config:    stored.ToWgQuick(),
	})
}

func (host *dashboardHost) handleAdvancedEditSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		NewName     string `json:"newName"`
		Config      string `json:"config"`
		ExpectedKey string `json:"expectedKey"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	settings := host.settings
	isAdmin := host.isAdmin
	busy := host.busy
	host.mu.Unlock()
	if !isAdmin {
		writeProblem(w, errAdminRequired, http.StatusForbidden)
		return
	}
	if busy != "" {
		writeProblem(w, errors.New(ktext("Wait for the current operation to finish.",
			"Дождитесь завершения текущей операции.")), http.StatusConflict)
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

	existing, err := manager.IPCClientTunnels()
	if err != nil {
		writeProblem(w, err, http.StatusBadGateway)
		return
	}
	for _, tunnel := range existing {
		if strings.EqualFold(tunnel.Name, body.Name) {
			continue
		}
		if strings.EqualFold(tunnel.Name, newName) {
			writeProblem(w, fmt.Errorf(ktext("Another tunnel already exists with the name “%s”.",
				"Туннель с именем «%s» уже существует."), newName), http.StatusBadRequest)
			return
		}
	}

	if body.Name == "" {
		if err := config.ValidateAppSelection(); err != nil {
			writeProblem(w, err, http.StatusBadRequest)
			return
		}
		created, err := manager.IPCClientNewTunnel(config)
		if err != nil {
			writeProblem(w, err, http.StatusBadRequest)
			return
		}
		host.finishTunnelEdit(created.Name, ktext("Tunnel created.", "Туннель создан."))
		writeState(w, host)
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
	currentKey := stored.Interface.PrivateKey.Public().String()
	if body.ExpectedKey != "" && body.ExpectedKey != currentKey {
		writeProblem(w, manager.ErrProfileIdentity, http.StatusConflict)
		return
	}
	// Keep the local routing choices, exactly like the native edit dialog.
	config.SetAppSelection(stored.AppSelection())
	config.DisabledApps = append([]string(nil), stored.DisabledApps...)
	config.SharedSubnets = append([]string(nil), stored.SharedSubnets...)
	config.LocalSharedSubnets = append([]string(nil), stored.LocalSharedSubnets...)
	config.PruneDisabledApps()
	config.AppRoutingDisabled = stored.AppRoutingDisabled
	if err := config.ValidateAppSelection(); err != nil {
		writeProblem(w, err, http.StatusBadRequest)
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
	saved, _, err := tunnel.ReplaceConfig(replaceKey, config)
	if err != nil {
		writeProblem(w, err, http.StatusBadRequest)
		return
	}
	if !saved {
		writeProblem(w, errors.New(ktext("The tunnel was not saved.", "Туннель не сохранён.")), http.StatusBadRequest)
		return
	}
	host.finishTunnelEdit(config.Name, ktext("Tunnel saved.", "Туннель сохранён."))
	writeState(w, host)
}

// finishTunnelEdit selects the saved profile and refreshes its details.
func (host *dashboardHost) finishTunnelEdit(name, message string) {
	host.mu.Lock()
	host.advancedSelected = name
	host.advancedDetails = nil
	host.advancedNotice = &dashboard.Message{Kind: dashboard.MessageInfo, Message: message}
	host.problems = nil
	host.mu.Unlock()
	host.refreshLocal()
	host.loadAdvancedDetails()
	host.requestPanelRefresh()
}
