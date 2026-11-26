//go:build windows && kaskad_uipreview

package ui

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// UI fixture: the production window and controls, with no panel, Windows
// credentials, manager-service IPC, driver or VPN connection.
func TestKaskadVisualPreview(t *testing.T) {
	view := os.Getenv("KASKAD_PREVIEW_VIEW")
	if view == "" {
		t.Skip("requires an interactive desktop and KASKAD_PREVIEW_VIEW")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	kRussian = func() bool { return true }
	IsAdmin = true
	w, err := newKaskadShell()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Dispose()
	p := w.kaskadPage
	p.storageOK = true
	switch view {
	case "login":
		p.server.SetText("https://panel.example.test")
		p.email.SetText("user@example.test")
		p.status.SetText("Войдите с аккаунтом панели.")
	case "home", "connected", "devices", "exits", "exits-small", "exits-drag":
		p.client, err = kaskad.New("https://panel.example.test", "")
		if err != nil {
			t.Fatal(err)
		}
		p.settings.Email, p.settings.DeviceID = "user@example.test", "example-test-id"
		p.local = &manager.Tunnel{Name: "Kaskad-preview"}
		p.localState = manager.TunnelStopped
		if view == "connected" || view == "exits" || view == "exits-small" || view == "exits-drag" {
			p.localState = manager.TunnelStarted
		}
		p.exitSummary = "Амстердам"
		p.details = dashboardDetails{exitPolicy: "Автоматически", subnetsKnown: true, subnets: 2, appsKnown: true, excludedApps: 3}
		p.setAccount(kaskad.Account{Email: p.settings.Email, Configs: []kaskad.Config{
			{ID: 1, Name: "windows", DeviceID: p.settings.DeviceID, Enabled: true, Internet: true, Handshake: time.Now().Add(-15 * time.Second).Unix()},
			{ID: 2, Name: "android", Enabled: true, Internet: true, RX: 2442418, TX: 8322225},
		}}, 1)
	default:
		t.Fatalf("unknown view %q", view)
	}
	w.showKaskad(view == "devices")
	width, _ := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_WIDTH"))
	height, _ := strconv.Atoi(os.Getenv("KASKAD_PREVIEW_HEIGHT"))
	if width > 0 && height > 0 {
		w.SetSize(walk.Size{Width: width, Height: height})
	}
	w.Show()
	if view == "exits" || view == "exits-small" || view == "exits-drag" {
		e := p.exitEditor
		trueValue, falseValue := true, false
		ms1, ms2, ms3 := 42.0, 58.0, 63.0
		e.enter(p.client, 1, false)
		e.setRows([]kaskad.Exit{
			{ID: 1, Name: "Амстердам", Country: "Нидерланды", Alive: &trueValue, Current: &trueValue, StatusFresh: true, RTTMS: &ms1},
			{ID: 2, Name: "Хельсинки", Country: "Финляндия", Alive: &trueValue, Current: &falseValue, StatusFresh: true, RTTMS: &ms2},
			{ID: 3, Name: "Франкфурт", Country: "Германия", Alive: &trueValue, Current: &falseValue, StatusFresh: true, RTTMS: &ms3},
		})
		if view == "exits" {
			time.AfterFunc(340*time.Millisecond, func() {
				w.Synchronize(func() {
					h, width := e.rowHeight(), e.list.ClientBoundsPixels().Width
					coords := func(x, y int) uintptr { return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16) }
					win.SendMessage(e.list.Handle(), win.WM_LBUTTONDOWN, 1, coords(width-15, h+h/2))
					win.SendMessage(e.list.Handle(), win.WM_LBUTTONDOWN, 1, coords(15, h/2))
					win.SendMessage(e.list.Handle(), win.WM_MOUSEMOVE, 1, coords(18, h+h*3/4))
					win.SendMessage(e.list.Handle(), win.WM_LBUTTONUP, 0, coords(18, h+h*3/4))
					if !slices.Equal(e.draft.IDs(), []int{2, 1, 3}) || e.draft.Pin != 2 || !e.save.Enabled() || !e.exitIsCurrent(e.draft.Rows[1]) {
						t.Errorf("drag/pin not applied to draft or current exit changed: %+v", e.draft)
					}
				})
			})
			time.AfterFunc(950*time.Millisecond, func() {
				w.Synchronize(func() {
					p.exitEditor.requestLeave(nil)
					if !e.confirming || !e.open {
						t.Error("leaving dirty exits did not produce inline confirmation")
					}
					e.cancelLeave()
					if e.confirming || !e.draft.Dirty() {
						t.Error("staying did not keep the draft")
					}
					e.requestLeave(nil)
					e.leave(nil)
				})
			})
		}
		if view == "exits-drag" {
			time.AfterFunc(310*time.Millisecond, func() {
				w.Synchronize(func() {
					h := e.rowHeight()
					coords := func(x, y int) uintptr { return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16) }
					win.SendMessage(e.list.Handle(), win.WM_LBUTTONDOWN, 1, coords(15, 2*h+h/2))
					win.SendMessage(e.list.Handle(), win.WM_MOUSEMOVE, 1, coords(18, 3))
					if e.drag != 2 || e.drop != 0 {
						t.Errorf("expected a drag at the rounded top border, source=%d gap=%d", e.drag, e.drop)
					}
				})
			})
		}
	}
	timer := time.AfterFunc(2*time.Second, func() {
		w.Synchronize(func() {
			client, side, main := w.ClientBoundsPixels(), w.sidebar.BoundsPixels(), w.content.BoundsPixels()
			if side.X != 0 || side.Y != 0 || main.Y != 0 || side.Height != client.Height ||
				main.Height != client.Height || main.X != side.Width || main.X+main.Width != client.Width {
				t.Errorf("shell does not cover the client area: client=%+v sidebar=%+v content=%+v", client, side, main)
			}
			footer := w.accountPanel.BoundsPixels()
			if footer.Y+footer.Height != side.Height {
				t.Errorf("account not anchored at bottom: %+v", footer)
			}
			if view == "home" || view == "connected" {
				page := p.homeBox.ClientBoundsPixels()
				rows := p.connectionArea.BoundsPixels()
				button := p.editApps.BoundsPixels()
				if button.Width < 1 || rows.Y+button.Y+button.Height > page.Height {
					t.Errorf("settings rows are clipped: page=%+v rows=%+v button=%+v", page, rows, button)
				}
				if view == "home" && p.exitStatus.Text() != "Нет активного выхода" {
					t.Error("disconnected state shows an active exit")
				}
				assertRoundedPreview(t, previewAncestor(p.vpnStatus, 3), previewAncestor(p.editApps, 2))
			}
			switch view {
			case "exits":
				if p.exitEditor.open || !p.connectionMenu.Visible() || p.connectionArea.Layout().(*kaskadLayout).slide != 0 {
					t.Error("back animation did not restore connection settings")
				}
			case "exits-small":
				if !p.exitEditor.frame.Visible() || p.exitEditor.list.ClientBoundsPixels().Height < p.exitEditor.rowHeight() ||
					p.connectionArea.Layout().(*kaskadLayout).slide != 1000 || p.connectionMenu.Visible() {
					t.Error("exit page is clipped or forward transition did not finish")
				}
				assertRoundedPreview(t, p.exitEditor.listCard, p.exitEditor.list)
			case "exits-drag":
				assertRoundedPreview(t, p.exitEditor.listCard, p.exitEditor.list)
				p.exitEditor.cancelDrag()
			case "login":
				assertRoundedPreview(t, p.signInBox, previewAncestor(p.server, 2), previewAncestor(p.password, 2))
			}
			walk.App().Exit(0)
		})
	})
	defer timer.Stop()
	w.Run()
}

func previewAncestor(w walk.Widget, levels int) walk.Window {
	for range levels {
		w = w.Parent().(walk.Widget)
	}
	return w
}

func assertRoundedPreview(t *testing.T, widgets ...walk.Window) {
	t.Helper()
	if kHighContrast() {
		return
	}
	getRgn := windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowRgn")
	pointIn := windows.NewLazySystemDLL("gdi32.dll").NewProc("PtInRegion")
	for _, w := range widgets {
		region, _, _ := kCreateRoundRgn.Call(0, 0, 1, 1, 1, 1)
		if region == 0 {
			t.Fatal("cannot allocate region for test")
		}
		size := w.BoundsPixels().Size()
		result, _, _ := getRgn.Call(uintptr(w.Handle()), region)
		corner, _, _ := pointIn.Call(region, 0, 0)
		center, _, _ := pointIn.Call(region, uintptr(size.Width/2), uintptr(size.Height/2))
		win.DeleteObject(win.HGDIOBJ(region))
		if result == 0 || corner != 0 || center == 0 {
			t.Errorf("expected rounded clipping region, got result=%d corner=%d center=%d, size=%+v", result, corner, center, size)
		}
	}
}
