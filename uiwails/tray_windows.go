//go:build windows

package uiwails

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/icon"
	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// trayRecheckInterval is the slow poll while the icon is missing. A missing
// icon is normally reported by the creation warning below, so this is only a
// backstop, not a hot loop.
const (
	trayRefreshInterval = 5 * time.Second
	trayRetryInterval   = 5 * time.Second
	trayWatchInterval   = 30 * time.Second
	// trayReassertTicks re-sends the icon about once a minute. The shell can
	// lose or misdraw a registered icon without telling us (notably around
	// logon); nothing else can put our pixels back.
	trayReassertTicks = 12
)

// ktext returns the string for the interface language. The language lookup hits
// the registry and the system API, so the answer is cached for the process.
var kRussian = sync.OnceValue(l18n.IsRussian)

func ktext(en, ru string) string {
	if kRussian() {
		return ru
	}
	return en
}

// trayController owns the notification icon and its menu. The window is looked
// up through the holder because the tray exists before the window does.
type trayController struct {
	app     *application.App
	holder  *windowHolder
	host    *dashboardHost
	logger  *slog.Logger
	request func()

	tray   *application.SystemTray
	status *application.MenuItem
	toggle *application.MenuItem

	signal chan struct{}
	done   chan struct{}
	once   sync.Once

	tunnelChanged  *manager.TunnelChangeCallback
	tunnelsChanged *manager.TunnelsChangeCallback

	// The tray and its cached labels belong to the Wails main thread once
	// the event loop starts.
	lastStatus  string
	lastToggle  string
	lastTip     string
	lastIcon    string
	lastEnabled bool

	quitting *atomic.Bool
	// failed is set by the log watcher when Wails reports that the icon
	// could not be registered with the shell.
	failed *atomic.Bool
}

func newTrayController(app *application.App, holder *windowHolder, host *dashboardHost, logger *slog.Logger, quit func(), quitting *atomic.Bool, failed *atomic.Bool) *trayController {
	tray := &trayController{
		app:      app,
		holder:   holder,
		host:     host,
		logger:   logger,
		request:  quit,
		quitting: quitting,
		failed:   failed,
		signal:   make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	tray.build()
	return tray
}

// build creates the notification icon with its menu and handlers. It is used
// at startup and again whenever a failed registration has to be retried.
func (tray *trayController) build() {
	menu := application.NewMenu()
	tray.status = menu.Add(ktext("Status: Unknown", "Статус: Неизвестно"))
	tray.status.SetEnabled(false)
	tray.toggle = menu.Add(ktext("No primary tunnel", "Основной туннель не выбран"))
	tray.toggle.SetEnabled(false)
	tray.toggle.OnClick(func(*application.Context) { tray.togglePrimary() })
	menu.AddSeparator()
	show := menu.Add(ktext("Show window", "Показать окно"))
	show.OnClick(func(*application.Context) { tray.showWindow() })
	menu.AddSeparator()
	about := menu.Add(ktext("About DEEPS KASKAD…", "О DEEPS KASKAD…"))
	about.OnClick(func(*application.Context) { showAbout(tray.app) })
	quitItem := menu.Add(ktext("Quit", "Выход"))
	quitItem.OnClick(func(*application.Context) { tray.request() })

	tray.tray = tray.app.SystemTray.New()
	tray.tray.SetIcon(icon.Product())
	tray.tray.SetTooltip(version.ProductName)
	tray.tray.SetMenu(menu)
	tray.tray.OnClick(tray.showWindow)
	tray.tray.OnDoubleClick(tray.showWindow)
	tray.lastStatus, tray.lastToggle, tray.lastTip, tray.lastIcon = "", "", "", ""
	tray.lastEnabled = false
}

// start registers for tunnel changes and begins the periodic refresh. The
// periodic pass keeps the tooltip correct even when an event is missed.
func (tray *trayController) start() {
	tray.tunnelChanged = manager.IPCClientRegisterTunnelChange(func(tunnel *manager.Tunnel, state, _ manager.TunnelState, err error) {
		if tunnel != nil {
			tray.host.recordTunnelChange(tunnel.Name, state, err)
		}
		tray.refresh()
	})
	tray.tunnelsChanged = manager.IPCClientRegisterTunnelsChange(func() {
		// Profile creation, replacement, rename or deletion can change the
		// cached public keys; re-read them on the next local refresh.
		tray.host.invalidateTunnelKeys()
		tray.refresh()
	})
	go tray.loop()
	go tray.watch()
	tray.refresh()
}

// watch recreates the notification icon when the shell refused it. The
// initial add races the shell at logon; Wails only re-adds icons that were
// registered before, so a failed first add needs an explicit retry here.
func (tray *trayController) watch() {
	// The first icon is created asynchronously during application startup.
	if !tray.waitSettled(10 * time.Second) {
		return
	}
	backoff := trayRetryInterval
	for {
		if tray.failed.CompareAndSwap(true, false) {
			tray.holder.trayReady.Store(false)
			tray.logger.Warn("tray icon was rejected by the shell; recreating")
			tray.recreate()
			if !tray.waitSettled(3 * time.Second) {
				return
			}
			if tray.failed.CompareAndSwap(true, false) {
				tray.logger.Warn("tray icon still rejected; retrying", "backoff", backoff)
				if !tray.sleepOrDone(backoff) {
					return
				}
				backoff *= 2
				if backoff > time.Minute {
					backoff = time.Minute
				}
				continue
			}
			backoff = trayRetryInterval
		}
		if tray.holder.trayReady.CompareAndSwap(false, true) {
			tray.logger.Info("tray icon registered")
		}
		if !tray.sleepOrDone(trayWatchInterval) {
			return
		}
	}
}

// waitSettled waits for a creation round to report its result. The Wails add
// is synchronous, so any failure is already logged when New returns; the
// grace only covers the asynchronous startup path.
func (tray *trayController) waitSettled(grace time.Duration) bool {
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		select {
		case <-tray.done:
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return true
}

func (tray *trayController) sleepOrDone(d time.Duration) bool {
	select {
	case <-tray.done:
		return false
	case <-time.After(d):
		return true
	}
}

// recreate drops the unregistered icon and builds a fresh one with the same
// menu and handlers. Labels are reapplied by the next refresh.
func (tray *trayController) recreate() {
	application.InvokeSync(func() {
		tray.tray.Destroy()
		tray.build()
	})
	tray.refresh()
}

func (tray *trayController) stop() {
	tray.once.Do(func() {
		close(tray.done)
		if tray.tunnelChanged != nil {
			tray.tunnelChanged.Unregister()
		}
		if tray.tunnelsChanged != nil {
			tray.tunnelsChanged.Unregister()
		}
	})
}

func (tray *trayController) loop() {
	ticker := time.NewTicker(trayRefreshInterval)
	defer ticker.Stop()
	ticks := 0
	for {
		reassert := false
		select {
		case <-tray.done:
			return
		case <-ticker.C:
			ticks++
			reassert = ticks%trayReassertTicks == 0
		case <-tray.signal:
		}
		tray.update(reassert)
	}
}

// refresh asks the loop for an immediate update; it never blocks the caller.
func (tray *trayController) refresh() {
	select {
	case tray.signal <- struct{}{}:
	default:
	}
}

func (tray *trayController) update(reassert bool) {
	host := tray.host
	host.mu.Lock()
	name := ""
	tunnelState := manager.TunnelUnknown
	if host.local != nil {
		name, tunnelState = host.local.Name, host.localState
	}
	selected := name != "" || host.primaryName() != "" || host.primaryKey() != ""
	primaryKey := strings.ToLower(name)
	failed := host.tunnelFailures[primaryKey]
	otherConnected := false
	for key, state := range host.tunnelStates {
		if key != primaryKey && state == manager.TunnelStarted {
			otherConnected = true
			break
		}
	}
	host.mu.Unlock()

	token := stateToken(tunnelState)
	if !selected {
		globalState, err := manager.IPCClientGlobalState()
		if err == nil {
			token = stateToken(globalState)
		}
	}
	token, text := trayStatus(token, selected, failed, otherConnected, ktext)
	application.InvokeAsync(func() { tray.apply(name, tunnelState, token, text, reassert) })
}

func (tray *trayController) apply(name string, tunnelState manager.TunnelState, token, text string, reassert bool) {
	if text != tray.lastStatus {
		tray.status.SetLabel(text)
		tray.lastStatus = text
	}

	tip := fmt.Sprintf("%s: %s", version.ProductName, text)
	if tip != tray.lastTip {
		tray.tray.SetTooltip(tip)
		tray.lastTip = tip
	}

	if key, image := trayIcon(token); key != tray.lastIcon || reassert {
		// Once Wails has separate handles for each theme, SetIcon only
		// replaces the light one.
		tray.tray.SetIcon(image)
		tray.tray.SetDarkModeIcon(image)
		if key != tray.lastIcon {
			tray.logger.Info("tray icon requested", "icon", key)
		}
		tray.lastIcon = key
	}

	label := ktext("No primary tunnel", "Основной туннель не выбран")
	enabled := false
	switch {
	case name == "":
	case tunnelState == manager.TunnelStarted:
		label = fmt.Sprintf(ktext(`Disconnect "%s"`, "Отключить «%s»"), name)
		enabled = true
	case tunnelState == manager.TunnelStopped:
		label = fmt.Sprintf(ktext(`Connect "%s"`, "Подключить «%s»"), name)
		enabled = true
	case tunnelState == manager.TunnelStarting:
		label = fmt.Sprintf(ktext(`Connecting "%s"…`, "Подключение «%s»…"), name)
	case tunnelState == manager.TunnelStopping:
		label = fmt.Sprintf(ktext(`Disconnecting "%s"…`, "Отключение «%s»…"), name)
	default:
		label = fmt.Sprintf(ktext(`Status of "%s" unavailable`, "Статус «%s» недоступен"), name)
	}
	if label != tray.lastToggle {
		tray.toggle.SetLabel(label)
		tray.lastToggle = label
	}
	if enabled != tray.lastEnabled {
		tray.toggle.SetEnabled(enabled)
		tray.lastEnabled = enabled
	}
}

// trayIcon uses the same state as the tooltip and menu.
func trayIcon(token string) (string, []byte) {
	switch token {
	case "error":
		return "error", icon.TrayError()
	case "connected":
		return "connected", icon.TrayConnected()
	case "connecting", "disconnecting":
		return "connecting", icon.TrayConnecting()
	default:
		return "offline", icon.TrayOffline()
	}
}

func (tray *trayController) showWindow() {
	if _, ok := tray.app.Window.GetByName("main"); !ok {
		if tray.quitting.Load() {
			return
		}
		tray.logger.Warn("main window is gone; recreating from the tray")
		go tray.recreateWindow()
		return
	}
	raiseApplicationWindow(tray.app, tray.holder.current())
}

// recreateWindow rebuilds a lost main window and brings it forward. It runs
// off the main thread because the first creation may wait for the screen
// list.
func (tray *trayController) recreateWindow() {
	window := buildMainWindow(tray.app, tray.holder, tray.logger, tray.quitting)
	raiseApplicationWindow(tray.app, window)
}

func (tray *trayController) togglePrimary() {
	host := tray.host
	host.mu.Lock()
	name := ""
	if host.local != nil {
		name = host.local.Name
	}
	key := host.primaryKey()
	if name == "" || key == "" || host.busy != "" {
		host.mu.Unlock()
		tray.refresh()
		return
	}

	resolver := func(context.Context) (tunnelChange, bool, error) {
		target, err := lookupNamedTunnel(name)
		if err != nil {
			return tunnelChange{}, false, err
		}
		if target.key != key {
			return tunnelChange{}, false, manager.ErrProfileIdentity
		}
		if target.state != manager.TunnelStarted && target.state != manager.TunnelStopped {
			return tunnelChange{}, false, manager.ErrTunnelChanging
		}
		start := target.state == manager.TunnelStopped
		return resolveTunnelChange(target.tunnel, target.key, target.state, start, func() *dashboard.Profile {
			return storedTunnelProfile(&target.tunnel)
		})
	}
	host.launchTunnelChangeLocked(resolver, false, func(err error) {
		if err != nil {
			tray.logger.Warn("cannot toggle the primary tunnel", "tunnel", name, "error", err)
		} else {
			tray.logger.Info("toggled the primary tunnel from the tray", "tunnel", name)
		}
		tray.refresh()
	})
	host.mu.Unlock()
	tray.refresh()
}
