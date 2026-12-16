//go:build windows

package uiwails

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	wgservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Handler contract
//
//	GET  /api/state                  -> dashboard.State (the only document the frontend renders)
//	POST /api/quit                   -> 204, stops the manager service and exits
//	POST /api/refresh                -> dashboard.State, reloads the local profile and panel data
//	POST /api/primary                {source:"panel"|"local", name}    -> State
//	POST /api/tunnel                 {action:"start"|"stop"}           -> State
//	POST /api/exits/pin              {id}                              -> State
//	POST /api/exits/move             {id, delta:-1|1}                  -> State
//	POST /api/exits/apply            {}                                -> State
//	POST /api/subnets/toggle         {id}                              -> State
//	POST /api/subnets/apply          {restart:bool}                    -> State
//	POST /api/routes/split           {}                                -> State
//	POST /api/routes/preset          {id, enabled}                     -> State
//	POST /api/routes/custom          {index?, name, icon, prefixes, disabled, shareApps} -> State
//	POST /api/routes/custom/delete   {index}                           -> State
//	POST /api/routes/custom/toggle   {index}                           -> State
//	POST /api/routes/selection       RouteSelectionInput                -> State (replaces the draft; apply:true applies it)
//	POST /api/routes/apply           {restart:bool}                    -> State
//	GET  /api/routes/icon?id=ID        -> preset icon bytes (PNG)
//	POST /api/apps/add               {} (opens the native file picker) -> State
//	POST /api/apps/edit              {index} (opens the native picker) -> State
//	POST /api/apps/remove            {path}                            -> State
//	POST /api/apps/toggle            {path, enabled}                   -> State
//	POST /api/apps/move              {path, index}                     -> State
//	POST /api/apps/routing           {enabled}                         -> State
//	POST /api/apps/mode              {vpnOnly}                         -> State
//	POST /api/apps/apply             {}                                -> State
//	POST /api/apps/group             {action, name, newName, apps}     -> State
//	POST /api/apps/folder            {} (opens the native folder picker) -> {folder, apps}
//	POST /api/apps/files             {} (opens the native file picker)   -> {apps}
//	GET  /api/log?cursor=all|N        -> {cursor, lines:[{time,text}]}
//	POST /api/advanced/tunnel        {name, action:"start"|"stop"}     -> State
//	POST /api/advanced/delete        {name}                            -> State
//	POST /api/advanced/import        {} (opens the native file picker) -> State
//	POST /api/advanced/export        {} (opens the native save dialog) -> State
//	POST /api/advanced/log/copy      {text}                            -> State
//	POST /api/advanced/log/save      {} (opens the native save dialog) -> State
//	POST /api/advanced/driver        {enable:bool}                     -> State
//	POST /api/advanced/driver/refresh {}                               -> State
//	POST /api/advanced/edit/open     {name} (opens the editor window)  -> 204
//	POST /api/advanced/edit/load     {name}                            -> {name, publicKey, config}
//	POST /api/advanced/edit/save     {name, newName, config, expectedKey, blockUntunneled, blockTouched, apps, vpnOnly, appRoutingDisabled} -> State
//	POST /api/advanced/apps/pick     {}                                -> {apps}
//	POST /api/panel/signin           {server, email, password}         -> State
//	POST /api/panel/signout          {}                                -> State
//	POST /api/panel/setup            {}                                -> State
//	GET  /api/about                  -> {version, wintun, go, os, arch, update?}
//	POST /api/about/open             {} (opens the About window)      -> 204
//	GET  /api/about/update           -> version.Update
//	POST /api/about/release          {tag, installer}                 -> 204 (opens GitHub)
//	POST /api/about/install          {tag}                            -> 204 (starts a background MSI download)
//	GET  /api/about/install/state    -> {phase, tag?, downloaded?, total?, error?}
//	POST /api/about/install/cancel   {tag?}                           -> 204 (cancels the download)
//	POST /api/about/install/run      {tag}                            -> 204 (starts Windows Installer)
//
// Operations that need the user's consent ask with a native Wails dialog from
// the handler. Panel sign-in and the update download return their result after
// the blocking work; other long operations set State.Busy and finish in the
// background, so the frontend polls /api/state.
func (host *dashboardHost) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", host.handleState)
	mux.HandleFunc("/api/quit", host.handleQuit)
	mux.HandleFunc("/api/refresh", host.handleRefresh)
	mux.HandleFunc("/api/primary", host.handlePrimary)
	mux.HandleFunc("/api/tunnel", host.handleTunnel)
	mux.HandleFunc("/api/tunnels/toggle", host.handleTunnelsToggle)

	mux.HandleFunc("/api/exits/pin", host.handleExitPin)
	mux.HandleFunc("/api/exits/move", host.handleExitMove)
	mux.HandleFunc("/api/exits/reorder", host.handleExitReorder)
	mux.HandleFunc("/api/exits/apply", host.handleExitApply)

	mux.HandleFunc("/api/subnets/toggle", host.handleSubnetToggle)
	mux.HandleFunc("/api/subnets/apply", host.handleSubnetApply)

	mux.HandleFunc("/api/routes/split", host.handleRouteSplit)
	mux.HandleFunc("/api/routes/preset", host.handleRoutePreset)
	mux.HandleFunc("/api/routes/custom", host.handleRouteCustomSave)
	mux.HandleFunc("/api/routes/custom/delete", host.handleRouteCustomDelete)
	mux.HandleFunc("/api/routes/custom/toggle", host.handleRouteCustomToggle)
	mux.HandleFunc("/api/routes/selection", host.handleRouteSelection)
	mux.HandleFunc("/api/routes/apply", host.handleRouteApply)
	mux.HandleFunc("/api/routes/icon", host.handleRouteIcon)

	mux.HandleFunc("/api/apps/add", host.handleAppAdd)
	mux.HandleFunc("/api/apps/installed", host.handleAppsInstalled)
	mux.HandleFunc("/api/apps/folder", host.handleAppsFolder)
	mux.HandleFunc("/api/apps/files", host.handleAppsFiles)
	mux.HandleFunc("/api/apps/paths", host.handleAppsAddPaths)
	mux.HandleFunc("/api/apps/icon", host.handleAppIcon)
	mux.HandleFunc("/api/apps/group", host.handleAppGroup)

	mux.HandleFunc("/api/devices", host.handleDevicesList)
	mux.HandleFunc("/api/devices/add", host.handleDevicesAdd)
	mux.HandleFunc("/api/devices/delete", host.handleDevicesDelete)
	mux.HandleFunc("/api/devices/toggle", host.handleDevicesToggle)
	mux.HandleFunc("/api/devices/traffic", host.handleDevicesTraffic)
	mux.HandleFunc("/api/devices/export", host.handleDevicesExport)
	mux.HandleFunc("/api/devices/exits", host.handleDeviceExits)
	mux.HandleFunc("/api/devices/exits/order", host.handleDeviceExitOrder)
	mux.HandleFunc("/api/apps/edit", host.handleAppEdit)
	mux.HandleFunc("/api/apps/remove", host.handleAppRemove)
	mux.HandleFunc("/api/apps/toggle", host.handleAppToggle)
	mux.HandleFunc("/api/apps/move", host.handleAppMove)
	mux.HandleFunc("/api/apps/routing", host.handleAppRouting)
	mux.HandleFunc("/api/apps/mode", host.handleAppMode)
	mux.HandleFunc("/api/apps/apply", host.handleAppApply)

	mux.HandleFunc("/api/log", host.handleLog)
	mux.HandleFunc("/api/advanced/tunnel", host.handleAdvancedTunnel)
	mux.HandleFunc("/api/advanced/delete", host.handleAdvancedDelete)
	mux.HandleFunc("/api/advanced/import", host.handleAdvancedImport)
	mux.HandleFunc("/api/advanced/import-link", host.handleAdvancedImportLink)
	mux.HandleFunc("/api/advanced/export", host.handleAdvancedExport)
	mux.HandleFunc("/api/advanced/log/copy", host.handleLogCopy)
	mux.HandleFunc("/api/advanced/log/save", host.handleLogSave)
	mux.HandleFunc("/api/advanced/driver", host.handleDriverSetup)
	mux.HandleFunc("/api/advanced/driver/refresh", host.handleDriverRefresh)
	mux.HandleFunc("/api/advanced/edit/open", host.handleAdvancedEditOpen)
	mux.HandleFunc("/api/advanced/edit/load", host.handleAdvancedEditLoad)
	mux.HandleFunc("/api/advanced/edit/save", host.handleAdvancedEditSave)
	mux.HandleFunc("/api/advanced/apps/pick", host.handleAdvancedAppsPick)
	mux.HandleFunc("/api/panel/signin", host.handlePanelSignIn)
	mux.HandleFunc("/api/panel/signout", host.handlePanelSignOut)
	mux.HandleFunc("/api/panel/setup", host.handlePanelSetup)
	mux.HandleFunc("/api/about", host.handleAbout)
	mux.HandleFunc("/api/about/open", host.handleAboutOpen)
	mux.HandleFunc("/api/about/update", host.handleAboutUpdate)
	mux.HandleFunc("/api/about/release", host.handleAboutRelease)
	mux.HandleFunc("/api/about/install", host.handleAboutInstall)
	mux.HandleFunc("/api/about/install/state", host.handleAboutInstallState)
	mux.HandleFunc("/api/about/install/cancel", host.handleAboutInstallCancel)
	mux.HandleFunc("/api/about/install/run", host.handleAboutInstallRun)
	return mux
}

func writeState(w http.ResponseWriter, host *dashboardHost) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(host.snapshot())
}

func invalidRequest(w http.ResponseWriter) {
	http.Error(w, ktext("Invalid request.", "Недопустимый запрос."), http.StatusBadRequest)
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		invalidRequest(w)
		return false
	}
	if len(body) == 0 {
		return true
	}
	if err := json.Unmarshal(body, target); err != nil {
		invalidRequest(w)
		return false
	}
	return true
}

func (host *dashboardHost) handleState(w http.ResponseWriter, r *http.Request) {
	writeState(w, host)
}

func (host *dashboardHost) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	go host.quit()
}

func (host *dashboardHost) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	host.problems = nil
	host.mu.Unlock()
	go host.refreshLocal()
	host.requestPanelRefreshMode(true)
	writeState(w, host)
}

func (host *dashboardHost) handlePrimary(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
		Name   string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	source := strings.ToLower(strings.TrimSpace(body.Source))
	if source != "local" && source != "panel" {
		invalidRequest(w)
		return
	}
	var key string
	if source == "local" && body.Name != "" {
		found := false
		if tunnels, err := manager.IPCClientTunnels(); err == nil {
			for index := range tunnels {
				if strings.EqualFold(tunnels[index].Name, body.Name) {
					public, err := tunnels[index].PublicKey()
					if err != nil || public == "" {
						break
					}
					found, key = true, public
					break
				}
			}
		}
		if !found {
			host.mu.Lock()
			host.problems = []dashboard.Problem{{
				Kind: dashboard.KindTunnel,
				Message: ktext("Could not read the selected tunnel's public key.",
					"Не удалось прочитать открытый ключ выбранного туннеля."),
			}}
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}

	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeProblem(w, errors.New(ktext("Wait for the current operation to finish.",
			"Дождитесь завершения текущей операции.")), http.StatusConflict)
		return
	}
	if source == "panel" && host.client == nil {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindPanel,
			Message: ktext("Sign in with your panel account first.", "Сначала войдите с аккаунтом панели."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	settings := host.settings
	settings.MainTunnelSource = source
	if source == "local" {
		// The selector's "no tunnel" entry clears the saved local choice.
		settings.MainTunnelName, settings.MainTunnelKey = body.Name, key
	}
	if err := settings.Save(); err != nil {
		host.problems = []dashboard.Problem{localizeProblem(err)}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	previous := host.primarySelectionLocked()
	host.settings = settings
	host.problems = nil
	selected := host.primarySelectionLocked()
	if previous != selected {
		if previous.key == "" {
			previous.key = host.profileID
		}
		if host.local != nil && previous.key != "" {
			host.primaryViews[previous] = host.primaryView
		}
		host.primaryView = host.primaryViews[selected]
		delete(host.primaryViews, selected)
		if host.local != nil {
			host.localState = host.tunnelStates[strings.ToLower(host.local.Name)]
		}
		host.primaryRevision++
		host.primaryLoading = host.local == nil && (selected.name != "" || selected.key != "")
		host.subnetsPending = false
		host.syncDraftsLocked(host.profileID)
	}
	host.mu.Unlock()

	go host.refreshLocal()
	host.requestPanelRefresh()
	writeState(w, host)
}

// handleTunnelsToggle starts or stops one named tunnel without touching the
// primary selection; the sidebar's quick action uses it.
func (host *dashboardHost) handleTunnelsToggle(w http.ResponseWriter, r *http.Request) {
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

	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		host.setProblem(localizeProblem(err))
		writeState(w, host)
		return
	}
	index := slices.IndexFunc(tunnels, func(tunnel manager.Tunnel) bool {
		return strings.EqualFold(tunnel.Name, body.Name)
	})
	if index < 0 {
		invalidRequest(w)
		return
	}
	target := &tunnels[index]
	key, err := target.PublicKey()
	if err != nil || key == "" {
		host.setProblem(dashboard.Problem{Kind: dashboard.KindTunnel, Message: ktext(
			"Could not read the selected tunnel's public key.",
			"Не удалось прочитать открытый ключ выбранного туннеля.")})
		writeState(w, host)
		return
	}
	state, err := target.State()
	if err != nil {
		host.setProblem(localizeProblem(err))
		writeState(w, host)
		return
	}
	switch state {
	case manager.TunnelStarting, manager.TunnelStopping:
		host.setProblem(dashboard.Problem{Kind: dashboard.KindBusy, Message: ktext(
			"Wait for the current operation to finish.", "Дождитесь завершения текущей операции.")})
		writeState(w, host)
		return
	case manager.TunnelStarted:
		if start {
			writeState(w, host)
			return
		}
	case manager.TunnelStopped:
		if !start {
			writeState(w, host)
			return
		}
	}
	if start {
		if stored, err := target.StoredConfig(); err == nil {
			profile := profileFromConfig(stored)
			if len(profile.Apps) > 0 && !profile.VPNOnly && !profile.AppRoutingDisabled {
				if name := splitTunnelConflict(); name != "" {
					host.setProblem(splitTunnelConflictProblem(name))
					writeState(w, host)
					return
				}
			}
		}
	}

	host.mu.Lock()
	if host.busy != "" {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindBusy,
			Message: ktext("Wait for the current operation to finish.", "Дождитесь завершения текущей операции."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.busy = "tunnel"
	host.problems = nil
	host.mu.Unlock()

	go func() {
		err := host.runTunnelAction(context.Background(), target, key, start)
		host.mu.Lock()
		host.busy = ""
		if err != nil {
			host.problems = []dashboard.Problem{localizeProblem(err)}
		}
		host.mu.Unlock()
		host.refreshLocal()
	}()
	writeState(w, host)
}

func (host *dashboardHost) handleTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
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
	if host.busy != "" {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindBusy,
			Message: ktext("Wait for the current operation to finish.", "Дождитесь завершения текущей операции."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if host.local == nil || host.primaryKey() == "" {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindProfileMissing,
			Message: ktext("Choose and set up a local tunnel first.", "Сначала выберите и настройте локальный туннель."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if start && host.profile != nil && len(host.profile.Apps) > 0 && !host.profile.VPNOnly && !host.profile.AppRoutingDisabled {
		if name := splitTunnelConflict(); name != "" {
			host.problems = []dashboard.Problem{splitTunnelConflictProblem(name)}
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}
	tunnel, key := host.local, host.primaryKey()
	host.busy = "tunnel"
	host.problems = nil
	host.mu.Unlock()

	go func() {
		err := host.runTunnelAction(context.Background(), tunnel, key, start)
		host.mu.Lock()
		host.busy = ""
		if err != nil {
			host.problems = []dashboard.Problem{localizeProblem(err)}
		}
		host.mu.Unlock()
		host.refreshLocal()
	}()
	writeState(w, host)
}

// syncPanelTunnelStart refreshes the VPN-only subnet policy before connecting
// this PC's panel profile, regardless of which tunnel is selected as primary.
func (host *dashboardHost) syncPanelTunnelStart(ctx context.Context, tunnel *manager.Tunnel, key string) error {
	host.mu.Lock()
	client := host.client
	own := host.own
	isAdmin := host.isAdmin
	ownName := host.settings.OwnTunnelName
	host.mu.Unlock()
	if !isAdmin || client == nil || own.ID <= 0 || ownName == "" ||
		!strings.EqualFold(tunnel.Name, ownName) {
		return nil
	}
	return syncAppVPNSubnets(ctx, client, own, tunnel, key)
}

func (host *dashboardHost) runTunnelAction(ctx context.Context, tunnel *manager.Tunnel, key string, start bool) error {
	if start {
		if err := host.syncPanelTunnelStart(ctx, tunnel, key); err != nil {
			return err
		}
	}
	return tunnel.SetRunningForKey(key, start)
}

// syncAppVPNSubnets refreshes the VPN-only subnet policy before connecting. It
// saves only the subnet list, never AllowedIPs, and never restarts a tunnel.
// The panel's SOCKS5 proxy address is included so selected applications and
// everything else on this PC can reach it through the tunnel.
func syncAppVPNSubnets(ctx context.Context, client *kaskad.Client, own kaskad.Config, tunnel *manager.Tunnel, key string) error {
	current, err := tunnel.StoredConfig()
	if err != nil {
		return err
	}
	if !current.VPNOnlyRouting() {
		return nil
	}
	var addresses []string
	for _, address := range current.Interface.Addresses {
		addresses = append(addresses, address.IP.String())
	}
	proxy := own.ProxyPrefix(addresses)
	if own.Socks && proxy == "" {
		log.Printf("panel proxy is enabled but has no usable address (gateway %q)", own.Gateway)
	}
	existing, err := conf.NormalizeSharedSubnets(current.SharedSubnets)
	if err != nil {
		return err
	}
	desired := existing
	requestCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	rows, panelErr := client.Subnets(requestCtx, own.ID)
	cancel()
	if panelErr == nil {
		prefixes, err := kaskad.SubnetPrefixes(rows)
		if err != nil {
			return err
		}
		desired, err = sharedSubnetsWithProxy(prefixes, proxy, log.Printf)
		if err != nil {
			return err
		}
	} else if proxy != "" {
		// Keep the saved list and still add the proxy while the panel is down.
		desired, err = sharedSubnetsWithProxy(existing, proxy, log.Printf)
		if err != nil {
			return err
		}
	}
	if slices.Equal(existing, desired) {
		return nil
	}
	return tunnel.SetSharedSubnets(key, desired)
}

// sharedSubnetsWithProxy adds the panel proxy prefix to a shared subnet list.
// The driver limit counts panel and local subnets together; when the list is
// full the proxy is left out instead of failing the connection. warnf reports
// the skip the same way the caller logs: log.Printf from background sync,
// host.logger.Warn from request handlers.
func sharedSubnetsWithProxy(prefixes []string, proxy string, warnf func(string, ...any)) ([]string, error) {
	values := slices.Clone(prefixes)
	if proxy != "" {
		values = append(values, proxy)
	}
	result, err := conf.NormalizeSharedSubnets(values)
	if err != nil || proxy == "" || len(result) <= conf.MaxAppVPNSharedSubnets {
		return result, err
	}
	warnf("skipping the panel proxy route: more than %d shared subnets", conf.MaxAppVPNSharedSubnets)
	return conf.NormalizeSharedSubnets(prefixes)
}

func (host *dashboardHost) handleExitPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if index := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID }); index >= 0 {
		host.exits.TogglePin(index)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    int `json:"id"`
		Delta int `json:"delta"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Delta == 0 || body.Delta > 1 || body.Delta < -1 {
		invalidRequest(w)
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	index := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID })
	if index >= 0 {
		gap := index + body.Delta
		if body.Delta > 0 {
			gap++
		}
		host.exits.Move(index, gap)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitReorder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    int `json:"id"`
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if len(host.exits.Rows) == 0 || body.Index < 0 || body.Index >= len(host.exits.Rows) ||
		!host.exitsLoaded || host.busy != "" || host.client == nil || !host.panelMode() || host.own.ID <= 0 {
		host.mu.Unlock()
		invalidRequest(w)
		return
	}
	from := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID })
	if from >= 0 {
		gap := body.Index
		if gap > from {
			gap++
		}
		host.exits.Move(from, gap)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitApply(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if host.busy != "" || host.client == nil || !host.panelMode() || host.own.ID <= 0 || !host.exitsLoaded || !host.exits.Dirty() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	draft, client, id := host.exits, host.client, host.own.ID
	host.busy, host.exitsErr = "exits", nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := draft.Save(ctx, client, id)

		host.mu.Lock()
		host.busy = ""
		if host.client == client && host.own.ID == id {
			host.exits = draft
			host.exitsErr = err
			host.exitOrderRevision++
		}
		host.mu.Unlock()
		if err == nil {
			host.requestPanelRefresh()
		}
	}()
	writeState(w, host)
}

func (host *dashboardHost) handleSubnetToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.busy == "" {
		if index := slices.IndexFunc(host.subnets.Rows, func(row kaskad.Subnet) bool { return row.ID == body.ID }); index >= 0 {
			host.subnets.Toggle(host.subnets.Rows[index])
			host.subnetsErr = nil
		}
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleSubnetApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart bool `json:"restart"`
	}
	if !decodeBody(w, r, &body) {
		return
	}

	host.mu.Lock()
	if host.busy != "" || host.client == nil || !host.panelMode() || host.local == nil || host.profile == nil ||
		host.own.ID <= 0 || host.primaryKey() == "" || !host.subnetsLoaded {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !host.subnets.Dirty() && !host.subnetsPending {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !host.isAdmin {
		host.subnetsErr = errAdminRequired
		host.mu.Unlock()
		writeState(w, host)
		return
	}

	profile := *host.profile
	settings := host.settings
	client, own := host.client, host.own
	tunnel, key := host.local, host.primaryKey()

	desired, err := kaskad.SubnetPrefixes(host.subnets.SelectedRows())
	var desiredNormalized []string
	if err == nil {
		// Keep the panel proxy reachable when the subnet selection changes.
		proxy := own.ProxyPrefix(profile.Addresses)
		if own.Socks && proxy == "" {
			host.logger.Warn("panel proxy is enabled but has no usable address", "gateway", own.Gateway)
		}
		desiredNormalized, err = sharedSubnetsWithProxy(desired, proxy, host.logger.Warn)
	}
	currentNormalized, sharedErr := conf.NormalizeSharedSubnets(profile.SharedSubnets)
	if err == nil && sharedErr != nil {
		err = sharedErr
	}
	required := dashboard.ServerRoutes(profile, own.Gateway)
	if settings.RouteConfigID == own.ID && settings.RouteSelection.Split {
		selected, selectErr := settings.RouteSelection.AllowedIPs(host.catalog.Presets)
		if selectErr != nil && !errors.Is(selectErr, kaskad.ErrNoRoutes) {
			err = selectErr
		}
		required = append(required, selected...)
	}
	var managed []string
	if settings.SubnetRouteConfigID == own.ID {
		managed = settings.SubnetManagedRoutes
	}
	var plan dashboard.SubnetPlan
	if err == nil {
		plan, err = dashboard.PlanSubnets(dashboard.SubnetPlanInput{
			Profile:       profile,
			Required:      required,
			Managed:       managed,
			Desired:       desiredNormalized,
			CurrentShared: currentNormalized,
		})
	}
	if err != nil {
		host.subnetsErr = err
		host.mu.Unlock()
		writeState(w, host)
		return
	}

	restart := plan.Changed && host.localState == manager.TunnelStarted
	if restart && !body.Restart {
		host.mu.Unlock()
		if !host.confirm(
			ktext("Reconnect the VPN?", "Переподключить VPN?"),
			ktext("The VPN will reconnect and current connections will drop. Continue?",
				"VPN будет переподключён, текущие соединения оборвутся. Продолжить?"),
			ktext("Reconnect", "Переподключить"), ktext("Cancel", "Отмена")) {
			writeState(w, host)
			return
		}
		host.mu.Lock()
		if host.busy != "" || host.client != client || host.primaryKey() != key {
			host.mu.Unlock()
			writeState(w, host)
			return
		}
		if host.localState != manager.TunnelStarted {
			restart = false
		}
	}
	serverDirty := host.subnets.Dirty()
	ids := host.subnets.IDs()
	host.busy, host.subnetsErr = "subnets", nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()

		var serverErr, localErr error
		saved, restarted := false, false
		if serverDirty {
			serverErr = client.SetSubnets(ctx, own.ID, ids)
		}
		if serverErr == nil && plan.Changed {
			saved, restarted, localErr = tunnel.ApplyRoutesAndSubnets(key, plan.Routes, desiredNormalized, restart)
			if restarted {
				localErr = errors.Join(localErr, waitForTunnelStart(ctx, tunnel))
			}
		}

		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(client, own.ID, key) {
			host.subnetsErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			return
		}
		host.subnetRevision++
		if serverErr != nil {
			host.subnetsErr = serverErr
			host.mu.Unlock()
			return
		}
		host.subnets.Commit()
		if saved || !plan.Changed {
			updated := host.settings
			updated.SubnetRouteConfigID, updated.SubnetManagedRoutes = own.ID, plan.Owned
			if err := updated.Save(); err != nil {
				localErr = errors.Join(localErr, err)
			} else {
				host.settings = updated
			}
		}
		host.subnetsPending = localErr != nil && !saved
		if localErr != nil {
			host.subnetsErr = errors.New(ktext("Subnets saved on the server, but local routes were not fully applied. Retry.",
				"Подсети сохранены на сервере, но локальные маршруты применены не полностью. Повторите."))
		} else {
			host.subnetsErr = nil
		}
		host.mu.Unlock()

		host.refreshLocal()
		host.requestPanelRefresh()
	}()
	writeState(w, host)
}

func (host *dashboardHost) handleRouteSplit(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		host.routes.ToggleSplit()
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleRoutePreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.ID == "" {
		invalidRequest(w)
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		selected := slices.Contains(host.routes.Draft.Presets, body.ID)
		if selected != body.Enabled {
			host.routes.TogglePreset(body.ID)
		}
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleRouteCustomToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		host.routes.ToggleCustom(body.Index)
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

// handleRouteCustomSave adds a custom route when index is missing and updates
// one otherwise. The HTML dialog sends the raw prefix text.
func (host *dashboardHost) handleRouteCustomSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index     *int   `json:"index"`
		Name      string `json:"name"`
		Icon      string `json:"icon"`
		Prefixes  string `json:"prefixes"`
		Disabled  bool   `json:"disabled"`
		ShareApps bool   `json:"shareApps"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	route, err := dashboard.BuildCustomRoute(dashboard.CustomRouteInput{
		Name:      body.Name,
		Icon:      body.Icon,
		Prefixes:  body.Prefixes,
		Disabled:  body.Disabled,
		ShareApps: body.ShareApps,
	})
	host.mu.Lock()
	if err != nil {
		host.routeErr = err
	} else if host.routes.Loaded() {
		if body.Index == nil || *body.Index < 0 {
			host.routes.AddCustom(route)
		} else {
			host.routes.ReplaceCustom(*body.Index, route)
		}
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleRouteCustomDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.routes.Loaded() {
		host.routes.RemoveCustom(body.Index)
		host.routeErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

// RouteSelectionInput is the transactional editor payload: the whole selection
// is replaced in one request, so closing the dialog without applying leaves no
// pending edits behind.
type RouteSelectionInput struct {
	Split   bool               `json:"split"`
	Presets []string           `json:"presets"`
	Custom  []RouteCustomInput `json:"custom"`
	Apply   bool               `json:"apply"`
	Restart bool               `json:"restart"`
}

// RouteCustomInput is one custom route group in the editor payload.
type RouteCustomInput struct {
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Prefixes  string `json:"prefixes"`
	Disabled  bool   `json:"disabled"`
	ShareApps bool   `json:"shareApps"`
}

func (host *dashboardHost) handleRouteSelection(w http.ResponseWriter, r *http.Request) {
	var body RouteSelectionInput
	if !decodeBody(w, r, &body) {
		return
	}

	var custom []kaskad.NamedRoute
	for _, input := range body.Custom {
		route, err := dashboard.BuildCustomRoute(dashboard.CustomRouteInput{
			Name:      input.Name,
			Icon:      input.Icon,
			Prefixes:  input.Prefixes,
			Disabled:  input.Disabled,
			ShareApps: input.ShareApps,
		})
		if err != nil {
			writeProblem(w, err, http.StatusBadRequest)
			return
		}
		custom = append(custom, route)
	}

	host.mu.Lock()
	if !host.routes.Loaded() {
		host.mu.Unlock()
		http.Error(w, ktext("The route list is no longer available.", "Список маршрутов больше недоступен."), http.StatusConflict)
		return
	}
	// The checkbox list selects what is visible on the main screen, not what
	// is routed. Preserve each visible preset's switch state from the draft.
	selection := host.routes.Draft.WithVisiblePresets(body.Presets)
	selection.Split = body.Split
	selection.Custom = custom
	if !body.Apply {
		host.routes.Draft = dashboard.CopySelection(selection)
		host.routeErr = nil
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	result, err := host.startRouteApplyLocked(selection, body.Restart)
	switch {
	case errors.Is(err, errRouteReconnectCanceled):
		w.Header().Set("X-Kaskad-Cancel", "reconnect")
		http.Error(w, "canceled", http.StatusConflict)
		return
	case err != nil:
		writeProblem(w, err, http.StatusConflict)
		return
	}
	if result != nil {
		select {
		case err = <-result:
			if err != nil {
				writeProblem(w, err, http.StatusInternalServerError)
				return
			}
		case <-r.Context().Done():
			return
		}
	}
	writeState(w, host)
}

func (host *dashboardHost) handleRouteApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restart bool `json:"restart"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	_, err := host.startRouteApplyLocked(host.routes.Draft, body.Restart)
	if err != nil && !errors.Is(err, errRouteReconnectCanceled) {
		host.mu.Lock()
		host.routeErr = err
		host.mu.Unlock()
	}
	writeState(w, host)
}

var errRouteReconnectCanceled = errors.New("route reconnect canceled")

// startRouteApplyLocked always releases the mutex. The list can return as soon
// as the job starts; the editor waits on the buffered result for this job.
func (host *dashboardHost) startRouteApplyLocked(selection kaskad.RouteSelection, restart bool) (<-chan error, error) {
	if host.busy != "" || host.client == nil || !host.panelMode() || host.local == nil || host.profile == nil ||
		host.own.ID <= 0 || host.primaryKey() == "" || !host.routes.Loaded() {
		host.mu.Unlock()
		return nil, errors.New(ktext("Routes cannot be applied right now. Try again.",
			"Сейчас маршруты нельзя применить. Повторите попытку."))
	}
	if !host.isAdmin {
		host.routeErr = errAdminRequired
		host.mu.Unlock()
		return nil, errAdminRequired
	}

	selection = dashboard.CopySelection(selection)
	client, own := host.client, host.own
	tunnel, key := host.local, host.primaryKey()
	reconnectPending := host.routeReconnectPending
	if dashboard.SameSelection(host.routes.Saved, selection) {
		host.routes.Draft = selection
		if reconnectPending {
			host.busy = "routes"
			host.mu.Unlock()
			result := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := resumeRouteTunnel(ctx, tunnel, key)
				host.mu.Lock()
				host.busy = ""
				if host.identityLocked(client, own.ID, key) {
					host.routeReconnectPending = err != nil
					host.routeErr = err
				} else {
					err = manager.ErrProfileIdentity
				}
				host.mu.Unlock()
				host.refreshLocal()
				result <- err
			}()
			return result, nil
		}
		host.routeErr = nil
		host.mu.Unlock()
		return nil, nil
	}
	presets := slices.Clone(host.catalog.Presets)
	settings := host.settings
	started := host.localState == manager.TunnelStarted
	reconnect := started || reconnectPending
	if started && !restart {
		host.busy = "routes"
		host.mu.Unlock()
		confirmed := host.confirm(
			ktext("Reconnect the VPN?", "Переподключить VPN?"),
			ktext("The VPN will reconnect and current connections will drop. Continue?",
				"VPN будет переподключён, текущие соединения оборвутся. Продолжить?"),
			ktext("Reconnect", "Переподключить"), ktext("Cancel", "Отмена"))
		host.mu.Lock()
		if !confirmed || !host.identityLocked(client, own.ID, key) || host.local == nil || !host.routes.Loaded() {
			host.busy = ""
			host.mu.Unlock()
			if !confirmed {
				return nil, errRouteReconnectCanceled
			}
			return nil, manager.ErrProfileIdentity
		}
		started = host.localState == manager.TunnelStarted
	}
	host.routes.Draft = dashboard.CopySelection(selection)
	host.busy, host.routeErr = "routes", nil
	host.mu.Unlock()

	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		current, err := tunnel.StoredConfig()
		if err != nil {
			host.failRoutes(err)
			result <- err
			return
		}
		profile := profileFromConfig(current)
		panelSubnets := current.SharedSubnets
		if selection.Split {
			requestCtx, cancelSubnets := context.WithTimeout(ctx, 7*time.Second)
			rows, panelErr := client.Subnets(requestCtx, own.ID)
			cancelSubnets()
			if panelErr == nil {
				if prefixes, prefixErr := kaskad.SubnetPrefixes(rows); prefixErr == nil {
					panelSubnets = prefixes
				}
			}
		}
		storedOriginal := []string(nil)
		if settings.RouteConfigID == own.ID {
			storedOriginal = settings.RouteOriginalIP
		}
		plan, err := dashboard.PlanRoutes(dashboard.RoutePlanInput{
			Profile:        *profile,
			Selection:      selection,
			Presets:        presets,
			StoredOriginal: storedOriginal,
			PanelSubnets:   panelSubnets,
			Gateway:        own.Gateway,
		})
		if err != nil {
			host.failRoutes(err)
			result <- err
			return
		}

		saved, restarted, applyErr := tunnel.ApplyRoutes(key, plan.Routes, plan.LocalShared, started)
		var reconnectErr error
		switch {
		case restarted:
			reconnectErr = waitForTunnelStart(ctx, tunnel)
		case saved && reconnect && applyErr == nil:
			reconnectErr = resumeRouteTunnel(ctx, tunnel, key)
		case saved && reconnect:
			reconnectErr = applyErr
		}
		if applyErr == nil {
			applyErr = reconnectErr
		}
		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(client, own.ID, key) {
			host.routeErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			result <- manager.ErrProfileIdentity
			return
		}
		if saved {
			host.routeReconnectPending = reconnectErr != nil
			updated := host.settings
			updated.RouteConfigID = own.ID
			updated.RouteSelection = selection
			updated.SubnetRouteConfigID, updated.SubnetManagedRoutes = own.ID, plan.SubnetOwned
			updated.RouteOriginalIP = plan.OriginalRoutes
			if err := updated.Save(); err != nil {
				applyErr = errors.Join(applyErr, err)
			} else {
				host.settings = updated
				host.routes.Draft = dashboard.CopySelection(selection)
				host.routes.Commit()
			}
		}
		host.routeErr = applyErr
		host.mu.Unlock()

		host.refreshLocal()
		host.requestPanelRefresh()
		result <- applyErr
	}()
	return result, nil
}

// resumeRouteTunnel resumes an interrupted reconnect without rewriting routes.
func resumeRouteTunnel(ctx context.Context, tunnel *manager.Tunnel, key string) error {
	state, err := tunnel.State()
	if err != nil {
		return err
	}
	if state == manager.TunnelStopped {
		if err := tunnel.SetRunningForKey(key, true); err != nil {
			return err
		}
	}
	return waitForTunnelStart(ctx, tunnel)
}

func (host *dashboardHost) failRoutes(err error) {
	host.mu.Lock()
	host.busy = ""
	host.routeErr = err
	host.mu.Unlock()
}

func (host *dashboardHost) handleAppToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.canEditAppsLocked() && slices.Contains(host.apps.Paths(), body.Path) {
		host.apps.SetEnabled(body.Path, body.Enabled)
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.canEditAppsLocked() {
		if index := slices.IndexFunc(host.apps.Paths(), func(path string) bool { return path == body.Path }); index >= 0 {
			host.apps.Remove(index)
			host.appsErr = nil
		}
	}
	host.mu.Unlock()
	writeState(w, host)
}

// handleAppMove reorders one application in the draft. Index is the final
// position after the source row is removed, like /api/exits/reorder: it is
// converted back to a gap before calling Move.
func (host *dashboardHost) handleAppMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Index int    `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	paths := host.apps.Paths()
	if host.canEditAppsLocked() && len(paths) > 0 &&
		body.Index >= 0 && body.Index < len(paths) {
		from := slices.IndexFunc(paths, func(path string) bool { return dashboard.AppKey(path) == dashboard.AppKey(body.Path) })
		if from >= 0 {
			gap := body.Index
			if gap > from {
				gap++
			}
			host.apps.Move(from, gap)
			host.appsErr = nil
		}
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppRouting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.canEditAppsLocked() && body.Enabled == host.apps.RoutingDisabled() {
		host.apps.ToggleRouting()
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VPNOnly bool `json:"vpnOnly"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if !host.canEditAppsLocked() || body.VPNOnly == host.apps.VPNOnly() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if body.VPNOnly && !vpnOnlyAvailable() {
		host.appsErr = wgservices.ErrorAppVPNDriver
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	host.apps.ToggleVPNOnly()
	host.appsErr = nil
	host.mu.Unlock()
	writeState(w, host)
}

// handleAppAdd opens the native file picker from Go, matching the native
// "Add apps…" flow.
func (host *dashboardHost) handleAppAdd(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if !host.canEditAppsLocked() || host.apps.VPNOnly() && !vpnOnlyAvailable() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !host.apps.RoutingDisabled() && !host.apps.VPNOnly() {
		if name := splitTunnelConflict(); name != "" {
			host.problems = []dashboard.Problem{splitTunnelConflictProblem(name)}
			host.mu.Unlock()
			writeState(w, host)
			return
		}
	}
	key := host.primaryKey()
	host.mu.Unlock()
	paths, err := host.pickExecutables(host.window())
	host.mu.Lock()
	if !host.canEditAppsLocked() || !host.identityLocked(nil, 0, key) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if err == nil {
		err = host.apps.AddPaths(paths)
	}
	if err != nil {
		host.appsErr = err
	} else if len(paths) > 0 {
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppEdit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	paths := host.apps.Paths()
	if !host.canEditAppsLocked() || body.Index < 0 || body.Index >= len(paths) {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	key, oldPath := host.primaryKey(), paths[body.Index]
	host.mu.Unlock()
	path, err := host.pickExecutable()
	host.mu.Lock()
	paths = host.apps.Paths()
	if !host.canEditAppsLocked() || !host.identityLocked(nil, 0, key) || body.Index >= len(paths) || paths[body.Index] != oldPath {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if err == nil && path != "" {
		err = host.apps.Replace(body.Index, path)
	}
	if err != nil {
		host.appsErr = err
	} else if path != "" {
		host.appsErr = nil
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAppApply(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if !host.canEditAppsLocked() || !host.apps.Dirty() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	tunnel, key := host.local, host.primaryKey()
	apps, off := host.apps.Selection()
	vpnOnly := host.apps.VPNOnly()
	routingDisabled := host.apps.RoutingDisabled()
	host.busy, host.appsErr = "apps", nil
	host.mu.Unlock()

	go func() {
		_, err := tunnel.SetAppSelection(key, apps, off, vpnOnly, routingDisabled)

		host.mu.Lock()
		host.busy = ""
		if !host.identityLocked(nil, 0, key) {
			host.appsErr = manager.ErrProfileIdentity
			host.mu.Unlock()
			return
		}
		if err != nil {
			host.appsErr = err
		} else {
			host.appsSaveRevision++
			host.apps.MarkSaved()
			host.appsErr = nil
		}
		host.mu.Unlock()

		if err == nil {
			host.refreshLocal()
		}
	}()
	writeState(w, host)
}

func (host *dashboardHost) canEditAppsLocked() bool {
	return host.busy == "" && host.profile != nil && host.local != nil && host.primaryKey() != "" && host.apps.Loaded() && host.isAdmin
}

// identityLocked reports whether the primary tunnel is still the one an
// operation started with. Names and keys are compared instead of pointers
// because the polling loop rebuilds the tunnel values.
func (host *dashboardHost) identityLocked(client *kaskad.Client, ownID int, key string) bool {
	if key != "" && host.primaryKey() != key {
		return false
	}
	if client != nil && host.client != client {
		return false
	}
	if ownID != 0 && host.own.ID != ownID {
		return false
	}
	return true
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

// handleAppsFiles opens the native multi-select file picker and returns the
// chosen executables. Like the folder scan, it does not change the selection;
// the group editor adds the paths.
func (host *dashboardHost) handleAppsFiles(w http.ResponseWriter, _ *http.Request) {
	type entry struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	paths, err := host.pickExecutables(host.window())
	apps := make([]entry, 0, len(paths))
	if err == nil {
		for _, path := range paths {
			apps = append(apps, entry{Name: dashboard.AppName(path), Path: path})
		}
	}
	writeJSON(w, struct {
		Apps []entry `json:"apps"`
	}{Apps: apps})
}

func (host *dashboardHost) executableDialog(window *application.WebviewWindow) *application.OpenFileDialogStruct {
	dialog := host.app.Dialog.OpenFile()
	dialog.SetTitle(ktext("Choose an executable", "Выберите исполняемый файл"))
	dialog.AddFilter(ktext("Windows applications (*.exe)", "Приложения Windows (*.exe)"), "*.exe")
	dialog.CanChooseFiles(true)
	dialog.CanChooseDirectories(false)
	if window != nil {
		dialog.AttachToWindow(window)
	}
	return dialog
}
