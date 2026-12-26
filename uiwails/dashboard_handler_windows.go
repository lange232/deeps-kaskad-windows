//go:build windows

package uiwails

import (
	"encoding/json"
	"io"
	"net/http"
)

// Handler contract
//
//	GET  /api/state                  -> dashboard.State (the only document the frontend renders)
//	POST /api/refresh                -> dashboard.State, reloads the local profile and panel data
//	POST /api/primary                {source:"panel"|"local", name}    -> State
//	POST /api/tunnel                 {action:"start"|"stop"}           -> State
//	POST /api/tunnels/toggle         {name, action:"start"|"stop"}      -> State
//	POST /api/exits/pin              {id}                              -> State
//	POST /api/exits/move             {id, delta:-1|1}                  -> State
//	POST /api/exits/reorder          {id, index}                       -> State
//	POST /api/exits/apply            {}                                -> State
//	POST /api/subnets/toggle         {id}                              -> State
//	POST /api/subnets/apply          {restart:bool}                    -> State
//	POST /api/routes/split           {}                                -> State
//	POST /api/routes/preset          {id, enabled}                     -> State
//	POST /api/routes/custom/toggle   {index}                           -> State
//	POST /api/routes/selection       RouteSelectionInput                -> State (replaces the draft; apply:true applies it)
//	POST /api/routes/apply           {restart:bool}                    -> State
//	GET  /api/routes/icon?id=ID        -> preset icon bytes (PNG)
//	POST /api/apps/add               {} (opens the native file picker) -> State
//	POST /api/apps/installed         {}                                -> {apps}
//	POST /api/apps/folder            {} (opens the native folder picker) -> {folder, apps}
//	POST /api/apps/files             {} (opens the native file picker)   -> {apps}
//	POST /api/apps/paths             {paths}                           -> State
//	GET  /api/apps/icon?size=N&path= -> executable icon PNG
//	POST /api/apps/group             {action, name, newName, apps}     -> State
//	POST /api/apps/edit              {index} (opens the native picker) -> State
//	POST /api/apps/remove            {path}                            -> State
//	POST /api/apps/toggle            {path, enabled}                   -> State
//	POST /api/apps/move              {path, index}                     -> State
//	POST /api/apps/routing           {enabled}                         -> State
//	POST /api/apps/mode              {vpnOnly}                         -> State
//	POST /api/apps/apply             {}                                -> State
//	GET  /api/devices                -> devicesView
//	POST /api/devices/add            {name}                            -> devicesView
//	POST /api/devices/delete         {id}                              -> devicesView
//	POST /api/devices/toggle         {id}                              -> devicesView
//	POST /api/devices/traffic        {id}                              -> trafficView
//	POST /api/devices/export         {id} (opens the native save dialog) -> devicesView
//	POST /api/devices/exits          {id}                              -> []Exit
//	POST /api/devices/exits/order    {id, original, order}             -> State
//	GET  /api/log?cursor=all|N        -> {cursor, lines:[{time,text}]}
//	POST /api/advanced/tunnel        {name, action:"start"|"stop"}     -> State
//	POST /api/advanced/delete        {name, confirm}                   -> State
//	POST /api/advanced/import        {} (opens the native file picker) -> State
//	POST /api/advanced/import-link   {link}                            -> State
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

func methodNotAllowed(w http.ResponseWriter) {
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		methodNotAllowed(w)
		return false
	}
	return true
}

func (host *dashboardHost) requireAdmin(w http.ResponseWriter) bool {
	if host.isAdmin {
		return true
	}
	writeProblem(w, errAdminRequired, http.StatusForbidden)
	return false
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) bool {
	if !requireMethod(w, r, http.MethodPost) {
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

func writeProblem(w http.ResponseWriter, err error, status int) {
	http.Error(w, localizeProblem(err).Message, status)
}
