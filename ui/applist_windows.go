package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// appList is an owner-drawn list. Absolute drawing keeps the icon, name, path
// and the three actions on fixed columns for every row, and the separators are
// part of the row itself.
type appList struct {
	*walk.ListBox
	page   *kaskadPageView
	rows   []appListRow
	brush  uintptr
	onEdit func(int)
	onFlip func(int)
	onDrop func(int)

	actionBitmap *walk.Bitmap
	actionCanvas *walk.Canvas
	actionSize   int32
	actionColor  walk.Color
}

type appListRow struct {
	path, name string
	on         bool
}

const appListRowHeight = 44

var appLists = make(map[win.HWND]*appList)
var appListParentProc, appListProc uintptr

func init() {
	appListParentProc = windows.NewCallback(appListParent)
	appListProc = windows.NewCallback(appListWndProc)
}

func newAppList(parent walk.Container, page *kaskadPageView, onEdit, onFlip, onDrop func(int)) (*appList, error) {
	list, err := walk.NewListBoxWithStyle(parent, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS|win.LBS_NOTIFY|win.LBS_NOINTEGRALHEIGHT)
	if err != nil {
		return nil, err
	}
	d := &appList{ListBox: list, page: page, onEdit: onEdit, onFlip: onFlip, onDrop: onDrop}
	if kSubclass.Find() != nil {
		list.Dispose()
		return nil, fmt.Errorf("native list controls are unavailable")
	}
	if ok, _, err := kSubclass.Call(uintptr(parent.Handle()), appListParentProc, uintptr(list.Handle()), 0); ok == 0 {
		list.Dispose()
		return nil, fmt.Errorf("initialize application list: %w", err)
	}
	appLists[list.Handle()] = d
	if ok, _, err := kSubclass.Call(uintptr(list.Handle()), appListProc, 1, 0); ok == 0 {
		delete(appLists, list.Handle())
		kRemoveSubclass.Call(uintptr(parent.Handle()), appListParentProc, uintptr(list.Handle()))
		list.Dispose()
		return nil, fmt.Errorf("initialize application list rows: %w", err)
	}
	if !kHighContrast() {
		d.brush, _, _ = kCreateBrush.Call(uintptr(kCard))
		win.SetWindowTheme(list.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	style := win.GetWindowLong(list.Handle(), win.GWL_STYLE)
	win.SetWindowLong(list.Handle(), win.GWL_STYLE, style&^win.WS_BORDER&^win.WS_HSCROLL)
	win.SetWindowPos(list.Handle(), 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
	list.Disposing().Attach(func() {
		delete(appLists, list.Handle())
		kRemoveSubclass.Call(uintptr(list.Handle()), appListProc, 1)
		kRemoveSubclass.Call(uintptr(parent.Handle()), appListParentProc, uintptr(list.Handle()))
		if d.brush != 0 {
			win.DeleteObject(win.HGDIOBJ(d.brush))
		}
		d.disposeActionIcons()
	})
	return d, nil
}

func (d *appList) SetRows(rows []appListRow) {
	d.rows = rows
	items := make([]string, len(rows))
	for i, row := range rows {
		items[i] = row.path
	}
	d.SetModel(items)
	d.setRowHeight()
	d.Invalidate()
}

func (d *appList) setRowHeight() {
	win.SendMessage(d.Handle(), win.LB_SETITEMHEIGHT, 0, uintptr(d.IntFrom96DPI(appListRowHeight)))
}

func appListParent(hwnd, msg, wp, lp, listID, _ uintptr) uintptr {
	if msg == win.WM_DRAWITEM && lp != 0 {
		dis := (*win.DRAWITEMSTRUCT)(unsafe.Pointer(lp))
		if uintptr(dis.HwndItem) == listID {
			if d := appLists[win.HWND(listID)]; d != nil {
				d.draw(dis)
				return 1
			}
		}
	}
	if msg == win.WM_CTLCOLORLISTBOX && lp == listID && !kHighContrast() {
		if d := appLists[win.HWND(listID)]; d != nil && d.brush != 0 {
			return d.brush
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func appListWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	h := win.HWND(hwnd)
	if msg == win.WM_WINDOWPOSCHANGED && (*win.WINDOWPOS)(unsafe.Pointer(lp)).Flags&win.SWP_NOSIZE == 0 {
		result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
		// Walk's ListBox bypasses SizeChanged. Repaint every row after the
		// native control updates its bounds, including during a live resize.
		if d := appLists[h]; d != nil {
			d.setRowHeight()
			win.RedrawWindow(h, nil, 0, win.RDW_INVALIDATE|win.RDW_ERASE|win.RDW_UPDATENOW)
		}
		return result
	}
	d := appLists[h]
	if d != nil && msg == win.WM_MOUSEWHEEL {
		top := int(win.SendMessage(h, win.LB_GETTOPINDEX, 0, 0))
		visible := d.ClientBoundsPixels().Height / max(1, d.IntFrom96DPI(appListRowHeight))
		delta := int16(win.HIWORD(uint32(wp)))
		if (delta > 0 && top <= 0) || (delta < 0 && top+visible >= len(d.rows)) {
			return win.SendMessage(d.page.Handle(), win.WM_MOUSEWHEEL, wp, lp)
		}
	}
	if d != nil && msg == win.WM_KEYDOWN && wp == win.VK_SPACE {
		if index := d.CurrentIndex(); index >= 0 && index < len(d.rows) {
			if d.onFlip != nil {
				d.onFlip(index)
			}
			return 0
		}
	}
	if d != nil && msg == win.WM_LBUTTONDOWN {
		result := win.SendMessage(win.HWND(hwnd), win.LB_ITEMFROMPOINT, 0, lp)
		index := int(int32(result) & 0xffff)
		if int32(result)>>16 == 0 && index >= 0 && index < len(d.rows) {
			x := int(int32(lp) & 0xffff)
			if x > 0x7fff {
				x = int(int32(lp) << 16 >> 16)
			}
			editX, flipX, dropX := d.actionZones(int(d.ClientBoundsPixels().Width))
			switch {
			case x >= editX && x < editX+d.IntFrom96DPI(24):
				if d.onEdit != nil {
					d.onEdit(index)
				}
				return 0
			case x >= dropX && x < dropX+d.IntFrom96DPI(24):
				if d.onDrop != nil {
					d.onDrop(index)
				}
				return 0
			case x >= flipX && x < flipX+d.IntFrom96DPI(46):
				if d.onFlip != nil {
					d.onFlip(index)
				}
				return 0
			}
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

// actionZones returns the left edge of the edit, switch and remove targets.
func (d *appList) actionZones(width int) (edit, flip, drop int) {
	dp := func(n int) int { return d.IntFrom96DPI(n) }
	drop = width - dp(12) - dp(24)
	flip = drop - dp(10) - dp(46)
	edit = flip - dp(10) - dp(24)
	return
}

func (d *appList) draw(dis *win.DRAWITEMSTRUCT) {
	r, dc := dis.RcItem, dis.HDC
	if dis.ItemID < 0 || int(dis.ItemID) >= len(d.rows) {
		kFill(dc, r, kCard)
		return
	}
	row := d.rows[dis.ItemID]
	bg := kCard
	if dis.ItemState&win.ODS_SELECTED != 0 {
		bg = 0x353535
	}
	if kHighContrast() {
		bg = walk.Color(win.GetSysColor(win.COLOR_WINDOW))
	}
	kFill(dc, r, bg)
	dp := func(n int32) int32 { return int32(d.IntFrom96DPI(int(n))) }
	cy := (r.Top + r.Bottom) / 2
	fg, muted := kText, kMuted
	if kHighContrast() {
		fg, muted = walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT)), walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT))
	}
	if int(dis.ItemID) != len(d.rows)-1 && !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left + dp(12), Right: r.Right - dp(12), Top: r.Bottom - 1, Bottom: r.Bottom}, kCardStroke)
	}
	iconX, iconSize := r.Left+dp(12), dp(20)
	if icon := routeExeIcon(row.path, int(iconSize)); icon != 0 {
		kDrawIconEx.Call(uintptr(dc), uintptr(iconX), uintptr(int32(cy)-iconSize/2), uintptr(icon),
			uintptr(iconSize), uintptr(iconSize), 0, 0, 3 /* DI_NORMAL */)
	} else {
		kRouteGlyph(dc, "app", iconX+iconSize/2, cy, iconSize/2-1, muted)
	}
	font := win.SendMessage(d.Handle(), win.WM_GETFONT, 0, 0)
	if font != 0 {
		old := win.SelectObject(dc, win.HGDIOBJ(font))
		defer win.SelectObject(dc, old)
	}
	win.SetBkMode(dc, win.TRANSPARENT)
	editX, flipX, dropX := d.actionZones(d.ClientBoundsPixels().Width)
	textRight := int32(editX) - dp(12)
	nameColor := fg
	if !row.on {
		nameColor = muted
	}
	win.SetTextColor(dc, win.COLORREF(nameColor))
	nameRect := win.RECT{Left: r.Left + dp(44), Top: r.Top, Right: r.Left + dp(236), Bottom: r.Bottom}
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(row.name), -1, &nameRect,
		win.DT_VCENTER|win.DT_SINGLELINE|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	win.SetTextColor(dc, win.COLORREF(muted))
	pathRect := win.RECT{Left: r.Left + dp(244), Top: r.Top, Right: textRight, Bottom: r.Bottom}
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(row.path), -1, &pathRect,
		win.DT_VCENTER|win.DT_SINGLELINE|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	d.drawActionIcons(dc, int32(editX)+dp(12), int32(dropX)+dp(12), cy, dp(20), fg)
	track := win.RECT{
		Left:   int32(flipX) + dp(2),
		Right:  int32(flipX) + dp(44),
		Top:    cy - dp(9),
		Bottom: cy + dp(9),
	}
	drawKaskadToggle(dc, track, row.on, false, dp)
}

func (d *appList) drawActionIcons(dc win.HDC, editX, dropX, cy, size int32, fg walk.Color) {
	if d.actionCanvas == nil || d.actionSize != size || d.actionColor != fg {
		d.disposeActionIcons()
		// Windows stores colors in BGR order; SVG expects RGB.
		foreground := fmt.Sprintf("#%02x%02x%02x", byte(fg), byte(fg>>8), byte(fg>>16))
		img, err := appActionImage(int(size), foreground)
		if err != nil {
			return
		}
		bitmap, err := walk.NewBitmapFromImageForDPI(img, d.DPI())
		if err != nil {
			return
		}
		canvas, err := walk.NewCanvasFromImage(bitmap)
		if err != nil {
			bitmap.Dispose()
			return
		}
		d.actionBitmap, d.actionCanvas = bitmap, canvas
		d.actionSize, d.actionColor = size, fg
	}

	src := d.actionCanvas.HDC()
	y := cy - size/2
	blend := win.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: win.AC_SRC_ALPHA}
	win.AlphaBlend(dc, editX-size/2, y, size, size, src, 0, 0, size, size, blend)
	win.AlphaBlend(dc, dropX-size/2, y, size, size, src, size, 0, size, size, blend)
}

func (d *appList) disposeActionIcons() {
	if d.actionCanvas != nil {
		d.actionCanvas.Dispose()
		d.actionBitmap.Dispose()
		d.actionCanvas, d.actionBitmap = nil, nil
	}
}

func appName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}
