//go:build windows

package uiwails

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/provision"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

func (host *dashboardHost) handlePanelSignIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Server   string `json:"server"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	server := strings.TrimSpace(body.Server)
	email := strings.TrimSpace(body.Email)
	if email == "" || body.Password == "" {
		writeProblem(w, errors.New(ktext("Enter your email and password.",
			"Введите электронную почту и пароль.")), http.StatusBadRequest)
		return
	}
	client, err := kaskad.New(server, "")
	if err != nil {
		writeProblem(w, err, http.StatusBadRequest)
		return
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errOperationBusy(), http.StatusConflict)
		return
	}
	host.busy = opSignIn
	host.problems = nil
	host.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	session, err := client.Login(ctx, email, body.Password)
	if err != nil {
		host.finishPanelOperation(nil)
		writeProblem(w, err, http.StatusBadGateway)
		return
	}
	authenticated, err := kaskad.New(client.Server(), session.Token)
	if err != nil {
		host.finishPanelOperation(nil)
		writeProblem(w, err, http.StatusBadGateway)
		return
	}

	host.mu.Lock()
	if ctx.Err() != nil {
		host.busy = ""
		host.mu.Unlock()
		return
	}
	settings := host.settings
	if !strings.EqualFold(settings.Server, client.Server()) || settings.Email != session.Email {
		// A different account owns different local selections.
		settings.OwnConfig = kaskad.Config{}
		settings.OwnTunnelName, settings.OwnTunnelKey = "", ""
		settings.RouteConfigID, settings.RouteOriginalIP = 0, nil
		settings.SubnetRouteConfigID, settings.SubnetManagedRoutes = 0, nil
		settings.PendingSubnetRoutes = nil
		settings.RouteSelection = kaskad.RouteSelection{}
	}
	settings.Server, settings.Email = client.Server(), session.Email
	settings.Token, settings.ExpiresAt = session.Token, session.ExpiresAt
	settings.MainTunnelSource = "panel"
	saveErr := settings.Save()
	host.settings = settings
	host.account = session.Account
	host.own = settings.OwnConfig
	host.catalog, host.catalogETag = loadCachedCatalog(settings)
	host.catalogFetched = time.Time{}
	host.primaryView = primaryView{}
	clear(host.primaryViews)
	host.primaryRevision++
	host.primaryLoading = host.primaryName() != "" || host.primaryKey() != ""
	host.exitsLoaded, host.subnetsLoaded, host.subnetsPending, host.subnetReconnectPending = false, false, false, false
	host.devicesErr, host.devicesRefreshErr = nil, nil
	host.setPanelClientLocked(authenticated)
	host.busy = opSetup
	host.mu.Unlock()
	if saveErr != nil {
		host.finishPanelOperation(saveErr)
		writeState(w, host)
		go host.refreshLocal()
		return
	}

	// Sign-in is complete; provisioning the local profile must not delay it.
	writeState(w, host)
	go func() {
		host.prepareDevice(authenticated, session.Account, host.isAdmin)
		host.finishPanelOperation(nil)
		host.refreshLocal()
		host.requestPanelRefreshMode(true)
	}()
}

func (host *dashboardHost) handlePanelSignOut(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	client := host.client
	if client == nil || host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.busy = opSignOut
	host.problems = nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := client.Logout(ctx)
		cancel()
		var failure *kaskad.HTTPError
		if errors.As(err, &failure) && failure.Status == 401 {
			err = nil // the token was already invalid
		}

		host.mu.Lock()
		settings := host.settings
		settings.Token, settings.ExpiresAt = "", 0
		saveErr := settings.Save()
		host.settings = settings
		host.account = kaskad.Account{}
		host.own = settings.OwnConfig
		host.primaryView = primaryView{}
		clear(host.primaryViews)
		host.primaryRevision++
		host.primaryLoading = host.primaryName() != "" || host.primaryKey() != ""
		host.exitsLoaded, host.subnetsLoaded, host.subnetsPending, host.subnetReconnectPending = false, false, false, false
		host.devicesErr, host.devicesRefreshErr = nil, nil
		host.setPanelClientLocked(nil)
		host.busy = ""
		host.mu.Unlock()

		if err != nil {
			host.setProblem(localizeProblem(err))
		}
		if saveErr != nil {
			host.setProblem(localizeProblem(saveErr))
		}
		host.refreshLocal()
	}()
	writeState(w, host)
}

func (host *dashboardHost) handlePanelSetup(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	client := host.client
	if client == nil || !host.isAdmin || host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.busy = opSetup
	host.problems = nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		account, err := client.Me(ctx)
		cancel()
		if err != nil {
			host.finishPanelOperation(err)
			return
		}
		host.prepareDevice(client, account, true)
		host.mu.Lock()
		host.busy = ""
		host.mu.Unlock()
		host.refreshLocal()
		host.requestPanelRefreshMode(true)
	}()
	writeState(w, host)
}

// prepareDevice resolves, creates and imports this PC's panel configuration
// exactly like the native "Set up this PC" action.
func (host *dashboardHost) prepareDevice(client *kaskad.Client, account kaskad.Account, allowProvision bool) {
	host.mu.Lock()
	settings := host.settings
	host.mu.Unlock()
	if client == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	account.Configs = append([]kaskad.Config(nil), account.Configs...)
	cfg := provision.OwnConfigFor(account, settings.DeviceID, settings.OwnConfig.ID)
	profiles, err := provision.ReadProfiles()
	if err != nil {
		host.setProblem(localizeProblem(err))
		return
	}
	var downloaded *conf.Config
	if cfg.ID == 0 && allowProvision {
		// The device id can be lost after a panel-side change; identify this
		// PC by its interface key before creating a duplicate.
		cfg, downloaded, err = profiles.FindOwnConfig(ctx, client, account)
		if err != nil {
			host.setProblem(localizeProblem(err))
			return
		}
	}
	if cfg.ID == 0 && allowProvision {
		cfg, err = client.Create(ctx, settings.DeviceID)
		if err != nil {
			host.setProblem(localizeProblem(err))
			return
		}
		cfg.DeviceID = settings.DeviceID
		account.Configs = append(account.Configs, cfg)
	}
	local, key, err := profiles.Resolve(ctx, client, cfg, settings, downloaded, allowProvision)

	var saveErr error
	host.mu.Lock()
	if host.client == client {
		// Apply the remembered device to the current settings under the lock,
		// so a certificate pin or session update made while provisioning was
		// running is not replaced by our earlier snapshot.
		updated := host.settings
		provision.RememberDevice(&updated, cfg, provision.LocalTunnelName(local), key)
		saveErr = updated.Save()
		host.settings = updated
		host.own = updated.OwnConfig
		host.account = account
	}
	host.invalidateTunnelKeysLocked()
	host.mu.Unlock()

	if err != nil {
		host.setProblem(localizeProblem(err))
	}
	if saveErr != nil {
		host.setProblem(localizeProblem(saveErr))
	}
	host.refreshLocal()
}

func (host *dashboardHost) finishPanelOperation(err error) {
	host.mu.Lock()
	host.busy = ""
	host.mu.Unlock()
	if err != nil {
		host.setProblem(localizeProblem(err))
	}
}
