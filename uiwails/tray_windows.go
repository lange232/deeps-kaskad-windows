//go:build windows

package uiwails

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/icon"
	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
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

func stateText(state manager.TunnelState) string {
	switch state {
	case manager.TunnelStarted:
		return ktext("Connected", "Подключено")
	case manager.TunnelStarting:
		return ktext("Connecting", "Подключение")
	case manager.TunnelStopping:
		return ktext("Disconnecting", "Отключение")
	case manager.TunnelStopped:
		return ktext("Disconnected", "Отключено")
	default:
		return ktext("Unknown", "Неизвестно")
	}
}

// trayController owns the notification icon and its menu. The window is looked
// up through the holder because the tray exists before the window does.
type trayController struct {
	app     *application.App
	holder  *windowHolder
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

	// Cached labels avoid rebuilding the native menu on every refresh. They
	// are only read and written on the Wails main thread, except during a
	// tray recreation, which serialises through mu.
	mu          sync.Mutex
	lastStatus  string
	lastToggle  string
	lastTip     string
	lastIcon    string
	lastEnabled bool
	reassert    bool
	// lastErrName and lastErr remember the most recent tunnel failure so the
	// tray can show the error icon while the failed tunnel stays selected.
	lastErrName string
	lastErr     error

	quitting *atomic.Bool
	// failed is set by the log watcher when Wails reports that the icon
	// could not be registered with the shell.
	failed *atomic.Bool
}

func newTrayController(app *application.App, holder *windowHolder, logger *slog.Logger, quit func(), quitting *atomic.Bool, failed *atomic.Bool) *trayController {
	tray := &trayController{
		app:      app,
		holder:   holder,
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
	tray.mu.Lock()
	defer tray.mu.Unlock()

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
}

// start registers for tunnel changes and begins the periodic refresh. The
// periodic pass keeps the tooltip correct even when an event is missed.
func (tray *trayController) start() {
	tray.tunnelChanged = manager.IPCClientRegisterTunnelChange(func(tunnel *manager.Tunnel, _, _ manager.TunnelState, err error) {
		tray.mu.Lock()
		if tunnel != nil {
			tray.lastErrName = tunnel.Name
			tray.lastErr = err
		}
		tray.mu.Unlock()
		tray.refresh()
	})
	tray.tunnelsChanged = manager.IPCClientRegisterTunnelsChange(tray.refresh)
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
	destroy := func() {
		tray.mu.Lock()
		defer tray.mu.Unlock()
		if tray.tray != nil {
			tray.tray.Destroy()
			tray.tray = nil
		}
	}
	application.InvokeSync(destroy)
	tray.build()
	tray.mu.Lock()
	tray.lastStatus, tray.lastToggle, tray.lastTip, tray.lastIcon = "", "", "", ""
	tray.lastEnabled = false
	tray.mu.Unlock()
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
		select {
		case <-tray.done:
			return
		case <-ticker.C:
			ticks++
			if ticks%trayReassertTicks == 0 {
				tray.mu.Lock()
				tray.reassert = true
				tray.mu.Unlock()
			}
		case <-tray.signal:
		}
		tray.update()
	}
}

// refresh asks the loop for an immediate update; it never blocks the caller.
func (tray *trayController) refresh() {
	select {
	case tray.signal <- struct{}{}:
	default:
	}
}

func (tray *trayController) update() {
	name, tunnelState := primaryTunnel()
	globalState, err := manager.IPCClientGlobalState()
	if err != nil {
		globalState = manager.TunnelUnknown
	}
	application.InvokeAsync(func() { tray.apply(name, tunnelState, globalState) })
}

func (tray *trayController) apply(name string, tunnelState, globalState manager.TunnelState) {
	tray.mu.Lock()
	defer tray.mu.Unlock()
	status := fmt.Sprintf(ktext("Status: %s", "Статус: %s"), stateText(globalState))
	if status != tray.lastStatus {
		tray.status.SetLabel(status)
		tray.lastStatus = status
	}

	tip := fmt.Sprintf("%s: %s", version.ProductName, stateText(globalState))
	if tip != tray.lastTip {
		tray.tray.SetTooltip(tip)
		tray.lastTip = tip
	}

	if key, image := trayIcon(name, tunnelState, globalState, tray.lastErrName, tray.lastErr); key != tray.lastIcon || tray.reassert {
		tray.tray.SetIcon(image)
		if key != tray.lastIcon {
			tray.logger.Info("tray icon set", "icon", key)
		}
		tray.lastIcon = key
	}
	tray.reassert = false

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
		label = fmt.Sprintf(ktext(`Connect "%s"`, "Подключить «%s»"), name)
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

// trayIcon picks the notification-area icon for the primary tunnel. The error
// icon wins over the state icon while the failed tunnel stays selected; the
// tooltip always names the state in words.
func trayIcon(name string, tunnelState, globalState manager.TunnelState, errName string, err error) (string, []byte) {
	if name != "" && err != nil && strings.EqualFold(name, errName) && tunnelState != manager.TunnelStarted {
		return "error", icon.TrayError()
	}
	switch globalState {
	case manager.TunnelStarted:
		return "connected", icon.TrayConnected()
	case manager.TunnelStarting, manager.TunnelStopping:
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
	name, _ := primaryTunnel()
	if name == "" {
		tray.refresh()
		return
	}
	if err := toggleTunnel(name); err != nil {
		tray.logger.Warn("cannot toggle the primary tunnel", "tunnel", name, "error", err)
	} else {
		tray.logger.Info("toggled the primary tunnel from the tray", "tunnel", name)
	}
	tray.refresh()
}

// primaryTunnel returns the configured primary tunnel and its current state.
// The name is reported even when the tunnel cannot be found in the manager, so
// the menu can explain the situation.
func primaryTunnel() (string, manager.TunnelState) {
	settings, err := kaskad.LoadSettings()
	if err != nil {
		return "", manager.TunnelUnknown
	}
	name := strings.TrimSpace(settings.MainTunnelName)
	panel := settings.MainTunnelSource == "panel" ||
		(settings.MainTunnelSource != "local" && settings.Token != "" && settings.ExpiresAt > time.Now().Unix())
	if panel {
		name = strings.TrimSpace(settings.OwnTunnelName)
	}
	if name == "" {
		return "", manager.TunnelUnknown
	}
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return name, manager.TunnelUnknown
	}
	for index := range tunnels {
		if !strings.EqualFold(tunnels[index].Name, name) {
			continue
		}
		state, err := tunnels[index].State()
		if err != nil {
			return name, manager.TunnelUnknown
		}
		return tunnels[index].Name, state
	}
	return name, manager.TunnelUnknown
}
