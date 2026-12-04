//go:build windows

package uiwails

import (
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/ui/icon"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const trayRefreshInterval = 5 * time.Second

// ktext returns the string for the interface language, following the helper
// used by the native interface. The language lookup hits the registry and the
// system API, so the answer is cached for the lifetime of the process.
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
	// are only read and written on the Wails main thread.
	lastStatus  string
	lastToggle  string
	lastTip     string
	lastEnabled bool
}

func newTrayController(app *application.App, holder *windowHolder, logger *slog.Logger, quit func()) *trayController {
	tray := &trayController{
		app:     app,
		holder:  holder,
		logger:  logger,
		request: quit,
		signal:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}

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
	about.OnClick(func(*application.Context) { tray.showAbout() })
	quitItem := menu.Add(ktext("Quit", "Выход"))
	quitItem.OnClick(func(*application.Context) { tray.request() })

	tray.tray = app.SystemTray.New()
	tray.tray.SetIcon(icon.Product())
	tray.tray.SetTooltip(version.ProductName)
	tray.tray.SetMenu(menu)
	tray.tray.OnClick(tray.showWindow)
	tray.tray.OnDoubleClick(tray.showWindow)
	return tray
}

// start registers for tunnel changes and begins the periodic refresh. The
// periodic pass keeps the tooltip correct even when an event is missed.
func (tray *trayController) start() {
	tray.tunnelChanged = manager.IPCClientRegisterTunnelChange(func(*manager.Tunnel, manager.TunnelState, manager.TunnelState, error) {
		tray.refresh()
	})
	tray.tunnelsChanged = manager.IPCClientRegisterTunnelsChange(tray.refresh)
	go tray.loop()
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
	for {
		select {
		case <-tray.done:
			return
		case <-ticker.C:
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

func (tray *trayController) showWindow() {
	raiseWindow(tray.holder.current())
}

// showAbout mirrors the native About dialog. The native message box keeps the
// dialog in front of the main window; a hidden window is not used as its owner.
func (tray *trayController) showAbout() {
	dialog := tray.app.Dialog.Info().
		SetTitle(ktext("About DEEPS KASKAD", "О DEEPS KASKAD")).
		SetMessage(aboutMessage())
	if window := tray.holder.current(); window != nil && window.IsVisible() {
		dialog.AttachToWindow(window)
	}
	dialog.Show()
}

func aboutMessage() string {
	details := fmt.Sprintf(ktext("App version: %s\nWintun version: %s\nGo version: %s\nOperating system: %s\nArchitecture: %s",
		"Версия приложения: %s\nВерсия Wintun: %s\nВерсия Go: %s\nОперационная система: %s\nАрхитектура: %s"),
		version.Number, version.WintunVersion(), strings.TrimPrefix(runtime.Version(), "go"), version.OsName(), version.Arch())
	return details + "\n\nCopyright © 2015-2022 Jason A. Donenfeld.\n" +
		"Copyright © 2024 AmneziaVPN. AmneziaWG is based on WireGuard,\n" +
		"changes and modifications made by AmneziaVPN.\n" +
		"DEEPS KASKAD modifications © 2026. All Rights Reserved."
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
