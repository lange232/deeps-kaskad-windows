//go:build windows

package uiwails

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/uiwails/windowstate"
	"deepskaskad/windows/version"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	defaultWindowWidth  = 980
	defaultWindowHeight = 700
	minWindowWidth      = 560
	minWindowHeight     = 520

	geometrySaveDelay = 750 * time.Millisecond
)

var windowLimits = windowstate.Limits{
	MinWidth:      minWindowWidth,
	MinHeight:     minWindowHeight,
	DefaultWidth:  defaultWindowWidth,
	DefaultHeight: defaultWindowHeight,
}

// windowHolder shares the single window with the tray and the activation
// message handler, which are both set up before the window itself exists.
type windowHolder struct {
	mu       sync.Mutex
	window   *application.WebviewWindow
	geometry *geometryStore
}

func (holder *windowHolder) current() *application.WebviewWindow {
	holder.mu.Lock()
	defer holder.mu.Unlock()
	return holder.window
}

// waitCurrent waits briefly for the main window to exist. A second launch may
// ask for activation before the window has been created.
func (holder *windowHolder) waitCurrent(timeout time.Duration) *application.WebviewWindow {
	deadline := time.Now().Add(timeout)
	for {
		if window := holder.current(); window != nil {
			return window
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (holder *windowHolder) set(window *application.WebviewWindow, geometry *geometryStore) {
	holder.mu.Lock()
	defer holder.mu.Unlock()
	holder.window, holder.geometry = window, geometry
}

// saveGeometry stores the last normal size and position. It is called from the
// application shutdown hook, while the window still exists.
func (holder *windowHolder) saveGeometry() {
	holder.mu.Lock()
	geometry := holder.geometry
	holder.mu.Unlock()
	if geometry != nil {
		geometry.save()
	}
}

// raiseWindow brings the window to the foreground. Show and Focus are safe to
// call from any goroutine; they marshal to the Wails main thread.
func raiseWindow(window *application.WebviewWindow) {
	if window == nil {
		return
	}
	window.UnMinimise()
	window.Show()
	// The always-on-top round trip works around the Windows foreground lock
	// when another process asked for the window.
	window.SetAlwaysOnTop(true)
	window.SetAlwaysOnTop(false)
	window.Focus()
}

// createWindow creates the main window once the platform screen list is
// available, so the remembered geometry can be clamped to the real work areas.
func createWindow(app *application.App, holder *windowHolder, logger *slog.Logger, quitting *atomic.Bool) {
	go func() {
		areas := waitForWorkAreas(app, 10*time.Second)
		saved := windowstate.Load()
		placement := windowstate.Fit(saved, areas, windowLimits)
		logger.Info("window geometry",
			"x", placement.X, "y", placement.Y,
			"width", placement.Width, "height", placement.Height,
			"centered", placement.Centered, "restored", saved != nil)

		options := application.WebviewWindowOptions{
			Title:            version.ProductName,
			Width:            placement.Width,
			Height:           placement.Height,
			MinWidth:         windowLimits.MinWidth,
			MinHeight:        windowLimits.MinHeight,
			BackgroundColour: application.NewRGB(0x16, 0x16, 0x16),
			InitialPosition:  application.WindowCentered,
		}
		if !placement.Centered {
			options.InitialPosition = application.WindowXY
			options.X, options.Y = placement.X, placement.Y
		}

		window := app.Window.NewWithOptions(options)
		// DWM forgets the dark frame when the window is first shown, so the
		// attribute is applied again on every show.
		window.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
			darkTitleBar(window, logger)
		})
		darkTitleBar(window, logger)
		geometry := &geometryStore{window: window, logger: logger}
		holder.set(window, geometry)
		geometry.track()

		// Closing the window only hides it; the application exits from the
		// tray menu or the explicit quit API.
		window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
			if quitting.Load() {
				return
			}
			event.Cancel()
			window.Hide()
			logger.Info("window hidden to the system tray")
		})
		logger.Info("window created")
	}()
}

// waitForWorkAreas waits until Wails has cached the screen list, then returns
// the work areas in device-independent pixels with the primary screen first.
func waitForWorkAreas(app *application.App, timeout time.Duration) []windowstate.Rect {
	deadline := time.Now().Add(timeout)
	for {
		if screens := app.Screen.GetAll(); len(screens) > 0 {
			return workAreas(screens)
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func workAreas(screens []*application.Screen) []windowstate.Rect {
	areas := make([]windowstate.Rect, 0, len(screens))
	primary := -1
	for index, screen := range screens {
		areas = append(areas, windowstate.Rect{
			X:      screen.WorkArea.X,
			Y:      screen.WorkArea.Y,
			Width:  screen.WorkArea.Width,
			Height: screen.WorkArea.Height,
		})
		if screen.IsPrimary && primary < 0 {
			primary = index
		}
	}
	if primary > 0 {
		areas[0], areas[primary] = areas[primary], areas[0]
	}
	return areas
}

// geometryStore persists the window rectangle after the user stops moving or
// resizing it. Only the normal (not maximised, minimised or fullscreen) state
// is remembered.
type geometryStore struct {
	window *application.WebviewWindow
	logger *slog.Logger

	mu    sync.Mutex
	timer *time.Timer
}

func (store *geometryStore) track() {
	store.window.RegisterHook(events.Common.WindowDidMove, func(*application.WindowEvent) { store.changed() })
	store.window.RegisterHook(events.Common.WindowDidResize, func(*application.WindowEvent) { store.changed() })
	store.window.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) { store.changed() })
}

func (store *geometryStore) changed() {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.timer != nil {
		store.timer.Stop()
	}
	store.timer = time.AfterFunc(geometrySaveDelay, store.save)
}

func (store *geometryStore) save() {
	store.mu.Lock()
	if store.timer != nil {
		store.timer.Stop()
		store.timer = nil
	}
	store.mu.Unlock()

	if store.window == nil || store.window.IsMaximised() || store.window.IsMinimised() || store.window.IsFullscreen() {
		return
	}
	bounds := store.window.Bounds()
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return
	}
	err := windowstate.Save(windowstate.Rect{
		X:      bounds.X,
		Y:      bounds.Y,
		Width:  bounds.Width,
		Height: bounds.Height,
	})
	if err != nil {
		store.logger.Warn("cannot save the window geometry", "error", err)
	}
}
