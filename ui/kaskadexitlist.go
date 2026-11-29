package ui

import (
	"fmt"
	"strings"
	"unsafe"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Use a native scrolling/keyboard-selectable list. Only its rows and the
// drag/pin hit targets are custom-drawn.
var exitLists = make(map[win.HWND]*kaskadExitList)
var exitListProc, exitListParentProc uintptr

func init() {
	exitListProc = windows.NewCallback(kaskadExitListProc)
	exitListParentProc = windows.NewCallback(kaskadExitListParentProc)
}

const exitDragTimer = 1

func (e *kaskadExitList) installList() error {
	list, parent := e.list.Handle(), e.body.Handle()
	if kSubclass.Find() != nil {
		return fmt.Errorf("native exit list controls are unavailable")
	}
	if ok, _, err := kSubclass.Call(uintptr(parent), exitListParentProc, uintptr(list), 0); ok == 0 {
		return fmt.Errorf("initialize exit row drawing: %w", err)
	}
	if ok, _, err := kSubclass.Call(uintptr(list), exitListProc, 1, 0); ok == 0 {
		kRemoveSubclass.Call(uintptr(parent), exitListParentProc, uintptr(list))
		return fmt.Errorf("initialize exit row controls: %w", err)
	}
	exitLists[list] = e
	if !kHighContrast() {
		e.listBrush, _, _ = kCreateBrush.Call(uintptr(kCard))
		win.SetWindowTheme(list, windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	style := win.GetWindowLong(list, win.GWL_STYLE)
	if !kHighContrast() {
		style &^= win.WS_BORDER
	}
	win.SetWindowLong(list, win.GWL_STYLE, style&^win.WS_HSCROLL)
	win.SetWindowPos(list, 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
	e.list.Disposing().Attach(func() {
		e.cancelDrag()
		delete(exitLists, list)
		kRemoveSubclass.Call(uintptr(list), exitListProc, 1)
		kRemoveSubclass.Call(uintptr(parent), exitListParentProc, uintptr(list))
		if e.listBrush != 0 {
			win.DeleteObject(win.HGDIOBJ(e.listBrush))
		}
	})
	e.setRowHeight()
	return nil
}

func (e *kaskadExitList) setRowHeight() {
	dpi := e.list.DPI()
	if dpi != e.dpi {
		e.dpi = dpi
		win.SendMessage(e.list.Handle(), win.LB_SETITEMHEIGHT, 0, uintptr(e.rowHeight()))
	}
}

func (e *kaskadExitList) rowHeight() int { return e.list.IntFrom96DPI(cabinetRowHeight) }

func (e *kaskadExitList) reloadList() {
	top := e.topIndex()
	sel := e.list.CurrentIndex()
	model := make([]string, 0, len(e.draft.Rows))
	for _, row := range e.draft.Rows {
		model = append(model, e.rowLabel(row))
	}
	e.list.SetModel(model)
	if sel >= 0 && sel < len(model) {
		e.list.SetCurrentIndex(sel)
	}
	e.setTopIndex(top)
	e.list.Invalidate()
}

func (e *kaskadExitList) rowLabel(row kaskad.Exit) string {
	parts := []string{rowText(row.Name), exitRowDetail(row)}
	if e.exitIsCurrent(row) {
		parts = append(parts, ktext("Active", "Активный"))
	}
	if pin := e.pinLabel(row); pin != "" {
		parts = append(parts, pin)
	}
	return strings.Join(parts, " · ")
}

func rowText(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\x00", "")), " ")
}

func (e *kaskadExitList) exitIsCurrent(row kaskad.Exit) bool {
	return e.page.localState == manager.TunnelStarted && row.StatusFresh && row.Current != nil && *row.Current
}

func (e *kaskadExitList) pinLabel(row kaskad.Exit) string {
	switch {
	case e.draft.Pin == row.ID && e.draft.PinChanged():
		return ktext("Will be pinned", "Будет закреплён")
	case e.draft.Pin == row.ID:
		return ktext("Pinned", "Закреплён")
	case e.draft.SavedPin() == row.ID && e.draft.PinChanged():
		return ktext("Will be unpinned", "Будет откреплён")
	default:
		return ""
	}
}

func (e *kaskadExitList) topIndex() int {
	return max(0, int(int32(win.SendMessage(e.list.Handle(), win.LB_GETTOPINDEX, 0, 0))))
}

func (e *kaskadExitList) setTopIndex(n int) {
	visible := max(1, e.list.ClientBoundsPixels().Height/max(1, e.rowHeight()))
	limit := max(0, len(e.draft.Rows)-visible)
	win.SendMessage(e.list.Handle(), win.LB_SETTOPINDEX, uintptr(min(max(n, 0), limit)), 0)
}

func (e *kaskadExitList) mouseRow(y int) int {
	if y < 0 || y >= e.list.ClientBoundsPixels().Height {
		return -1
	}
	i := e.topIndex() + y/max(1, e.rowHeight())
	if i >= len(e.draft.Rows) {
		return -1
	}
	return i
}

func (e *kaskadExitList) updateDrop(y int) {
	e.pointerY = y
	h := e.list.ClientBoundsPixels().Height
	e.edge = 0
	edgeSize := e.list.IntFrom96DPI(18)
	if y < edgeSize {
		e.edge = -1
	} else if y >= h-edgeSize {
		e.edge = 1
	}
	rh := max(1, e.rowHeight())
	e.drop = min(len(e.draft.Rows), e.topIndex()+(min(max(y, 0), h)+rh/2)/rh)
	e.list.Invalidate()
}

func (e *kaskadExitList) finishDrag(index int) {
	if e.drag >= 0 {
		win.KillTimer(e.list.Handle(), exitDragTimer)
		source := e.drag
		e.drag, e.drop, e.edge = -1, -1, 0
		if to := e.draft.Move(source, index); to >= 0 {
			e.reloadList()
			e.list.SetCurrentIndex(to)
			e.changed()
		}
		e.list.Invalidate()
	}
}

func (e *kaskadExitList) cancelDrag() {
	if e.drag >= 0 {
		e.finishDrag(-1)
		win.ReleaseCapture()
	}
}

func kaskadExitListProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	h := win.HWND(hwnd)
	e := exitLists[h]
	if e != nil {
		x, y := int(int16(lp)), int(int16(lp>>16))
		switch msg {
		case win.WM_WINDOWPOSCHANGED:
			resized := (*win.WINDOWPOS)(unsafe.Pointer(lp)).Flags&win.SWP_NOSIZE == 0
			result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
			if resized {
				// Walk's ListBox bypasses SizeChanged on resize. Repaint the full
				// rows after the native control has updated their bounds.
				e.setRowHeight()
				win.RedrawWindow(h, nil, 0, win.RDW_INVALIDATE|win.RDW_ERASE|win.RDW_UPDATENOW)
			}
			return result
		case win.WM_LBUTTONDOWN:
			if e.loaded && !e.saving {
				row := e.mouseRow(y)
				if row >= 0 {
					if x >= e.list.ClientBoundsPixels().Width-e.list.IntFrom96DPI(45) {
						e.list.SetFocus()
						e.list.SetCurrentIndex(row)
						e.draft.TogglePin(row)
						e.reloadList()
						e.changed()
						return 0
					}
					if x < e.list.IntFrom96DPI(35) {
						e.list.SetFocus()
						e.list.SetCurrentIndex(row)
						e.drag = row
						win.SetCapture(h)
						win.SetTimer(h, exitDragTimer, 75, 0)
						e.updateDrop(y)
						return 0
					}
				}
			}
		case win.WM_MOUSEMOVE:
			if e.drag >= 0 {
				e.updateDrop(y)
				return 0
			}
		case win.WM_LBUTTONUP:
			if e.drag >= 0 {
				e.updateDrop(y)
				index := e.drop
				if x < 0 || x >= e.list.ClientBoundsPixels().Width {
					index = -1
				}
				e.finishDrag(index)
				win.ReleaseCapture()
				return 0
			}
		case win.WM_TIMER:
			if wp == exitDragTimer && e.drag >= 0 {
				if e.edge != 0 {
					old := e.topIndex()
					e.setTopIndex(old + e.edge)
					if e.topIndex() != old {
						e.updateDrop(e.pointerY)
					}
				}
				return 0
			}
		case win.WM_CAPTURECHANGED:
			e.finishDrag(-1)
		case win.WM_CANCELMODE:
			e.cancelDrag()
		case win.WM_KEYDOWN:
			if wp == win.VK_ESCAPE && e.drag >= 0 {
				e.cancelDrag()
				return 0
			}
			if e.loaded && !e.saving {
				row := e.list.CurrentIndex()
				switch {
				case row >= 0 && wp == win.VK_SPACE:
					if lp&(1<<30) == 0 {
						e.draft.TogglePin(row)
						e.reloadList()
						e.changed()
					}
					return 0
				case row >= 0 && (wp == win.VK_UP || wp == win.VK_DOWN) && win.GetKeyState(win.VK_CONTROL) < 0:
					gap := row - 1
					if wp == win.VK_DOWN {
						gap = row + 2
					}
					if to := e.draft.Move(row, gap); to >= 0 {
						e.reloadList()
						e.list.SetCurrentIndex(to)
						e.changed()
					}
					return 0
				}
			}
		case win.WM_MOUSEWHEEL:
			if e.drag < 0 {
				top := e.topIndex()
				visible := e.list.ClientBoundsPixels().Height / max(1, e.rowHeight())
				delta := int16(win.HIWORD(uint32(wp)))
				if (delta > 0 && top == 0) || (delta < 0 && top+visible >= len(e.draft.Rows)) {
					return win.SendMessage(e.page.homeView.Handle(), uint32(msg), wp, lp)
				}
			}
			e.list.Invalidate()
		case win.WM_SETFOCUS, win.WM_KILLFOCUS, win.WM_VSCROLL:
			e.list.Invalidate()
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func kaskadExitListParentProc(hwnd, msg, wp, lp, id, _ uintptr) uintptr {
	if msg == win.WM_DRAWITEM && lp != 0 {
		dis := (*win.DRAWITEMSTRUCT)(unsafe.Pointer(lp))
		if uintptr(dis.HwndItem) == id {
			if e := exitLists[dis.HwndItem]; e != nil {
				e.drawRow(dis)
				return 1
			}
		}
	}
	if msg == win.WM_CTLCOLORLISTBOX && lp == id && !kHighContrast() {
		if e := exitLists[win.HWND(id)]; e != nil && e.listBrush != 0 {
			return e.listBrush
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func (e *kaskadExitList) drawRow(dis *win.DRAWITEMSTRUCT) {
	index, dc, r := int(dis.ItemID), dis.HDC, dis.RcItem
	bg, fg, muted, accent, blue := kCard, kText, kMuted, kAccent, kBlue
	if kHighContrast() {
		bg = walk.Color(win.GetSysColor(win.COLOR_WINDOW))
		fg = walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT))
		muted, accent, blue = fg, fg, fg
	}
	kFill(dc, r, bg)
	if index < 0 || index >= len(e.draft.Rows) {
		return
	}
	dp := func(n int) int32 { return int32(e.list.IntFrom96DPI(n)) }
	row := e.draft.Rows[index]
	cy := (r.Top + r.Bottom) / 2
	if e.drag == index && !kHighContrast() {
		active := win.RECT{Left: r.Left + dp(4), Right: r.Right - dp(4), Top: r.Top + dp(2), Bottom: r.Bottom - dp(2)}
		kRoundedOutline(dc, active, dp(12), 0x6a605a)
	}

	font := win.SendMessage(e.list.Handle(), win.WM_GETFONT, 0, 0)
	if font != 0 {
		old := win.SelectObject(dc, win.HGDIOBJ(font))
		defer win.SelectObject(dc, old)
	}
	win.SetBkMode(dc, win.TRANSPARENT)
	text := func(s string, r win.RECT, color walk.Color, align uint32) {
		win.SetTextColor(dc, win.COLORREF(color))
		win.DrawTextEx(dc, windows.StringToUTF16Ptr(s), -1, &r, align|win.DT_VCENTER|win.DT_SINGLELINE|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	}
	const left = win.DT_LEFT
	pinned := e.draft.Pin == row.ID
	dot := exitStatusColor(row)
	if kHighContrast() {
		dot = fg
	}
	kDot(dc, r.Left+dp(36), cy, dp(3), dot)
	parts := []struct {
		text  string
		color walk.Color
	}{
		{rowText(row.Name), fg},
		{" · " + exitRowDetail(row), muted},
	}
	if e.exitIsCurrent(row) {
		parts = append(parts, struct {
			text  string
			color walk.Color
		}{" · " + ktext("Active", "Активный"), blue})
	}
	if pin := e.pinLabel(row); pin != "" {
		parts = append(parts, struct {
			text  string
			color walk.Color
		}{" · " + pin, blue})
	}
	x, limit := r.Left+dp(48), r.Right-dp(52)
	for _, part := range parts {
		if x >= limit {
			break
		}
		measure := win.RECT{}
		win.DrawTextEx(dc, windows.StringToUTF16Ptr(part.text), -1, &measure, win.DT_CALCRECT|win.DT_SINGLELINE|win.DT_NOPREFIX, nil)
		width := measure.Right - measure.Left
		text(part.text, win.RECT{Left: x, Right: min(x+width, limit), Top: r.Top, Bottom: r.Bottom}, part.color, left)
		if x+width > limit {
			break
		}
		x += width
	}

	for _, dx := range []int32{dp(15), dp(20)} {
		for _, dy := range []int32{-dp(5), 0, dp(5)} {
			point := win.RECT{Left: r.Left + dx, Top: cy + dy, Right: r.Left + dx + dp(2), Bottom: cy + dy + dp(2)}
			kFill(dc, point, muted)
		}
	}
	pinColor, pinBG, pinBorder := muted, walk.Color(0x343434), kCardStroke
	if pinned {
		pinColor, pinBG, pinBorder = blue, 0x523e29, kBlue
	}
	if !kHighContrast() {
		button := win.RECT{Left: r.Right - dp(41), Top: cy - dp(11), Right: r.Right - dp(8), Bottom: cy + dp(11)}
		kFill(dc, button, pinBG)
		kRoundedOutline(dc, button, 0, pinBorder)
	}
	drawExitPin(dc, r.Right-dp(25), cy, dp(1), pinColor)
	if !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left, Right: r.Right, Top: r.Bottom - 1, Bottom: r.Bottom}, kCardStroke)
	}
	if e.drag >= 0 && e.drop != e.drag && e.drop != e.drag+1 {
		left, right := r.Left+dp(10), r.Right-dp(10)
		if e.drop == index {
			kFill(dc, win.RECT{Left: left, Right: right, Top: r.Top + dp(2), Bottom: r.Top + dp(4)}, accent)
		} else if index == len(e.draft.Rows)-1 && e.drop == index+1 {
			kFill(dc, win.RECT{Left: left, Right: right, Top: r.Bottom - dp(4), Bottom: r.Bottom - dp(2)}, accent)
		}
	}
	if e.list.Focused() && e.list.CurrentIndex() == index && e.drag < 0 {
		focus := win.RECT{Left: r.Left + dp(4), Right: r.Right - dp(4), Top: r.Top + dp(2), Bottom: r.Bottom - dp(2)}
		if kHighContrast() {
			win.DrawFocusRect(dc, &focus)
		} else {
			kRoundedOutline(dc, focus, dp(12), 0x6a605a)
		}
	}
}

func drawExitPin(dc win.HDC, x, y, stroke int32, color walk.Color) {
	pen, _, _ := kCreatePen.Call(0, uintptr(stroke), uintptr(color))
	old := win.SelectObject(dc, win.HGDIOBJ(pen))
	line := func(x1, y1, x2, y2 int32) {
		win.MoveToEx(dc, int(x+stroke*x1), int(y+stroke*y1), nil)
		win.LineTo(dc, x+stroke*x2, y+stroke*y2)
	}
	line(-2, -8, 7, 1)
	line(7, 1, 3, 1)
	line(3, 1, 0, 4)
	line(0, 4, -5, -1)
	line(-5, -1, -2, -4)
	line(-2, -4, -2, -8)
	line(-3, 1, -8, 6)
	win.SelectObject(dc, old)
	win.DeleteObject(win.HGDIOBJ(pen))
}

func exitRowDetail(row kaskad.Exit) string {
	status := exitStatusText(row)
	if country := rowText(row.Country); country != "" {
		return country + " · " + status
	}
	return status
}

func exitStatusText(row kaskad.Exit) string {
	switch {
	case !row.StatusFresh || row.Alive == nil:
		return ktext("status unavailable", "статус неизвестен")
	case !*row.Alive:
		return ktext("offline", "недоступен")
	case row.Degraded != nil && *row.Degraded:
		return ktext("degraded", "нестабильный")
	case row.RTTMS != nil:
		return fmt.Sprintf(ktext("%.0f ms", "%.0f мс"), *row.RTTMS)
	default:
		return ktext("available", "доступен")
	}
}
