package ui

import (
	"fmt"
	"unsafe"

	"deepskaskad/windows/kaskad"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

type deviceRow struct {
	Config kaskad.Config
	ThisPC bool
}

type deviceList struct {
	*walk.ListBox
	rows      []deviceRow
	parent    win.HWND
	listBrush uintptr
	mono      win.HFONT
	onSelect  func(index int)
}

var deviceLists = make(map[win.HWND]*deviceList)
var deviceListParentProc, deviceListProc uintptr

func init() {
	deviceListParentProc = windows.NewCallback(deviceListParent)
	deviceListProc = windows.NewCallback(deviceListWndProc)
}

func newDeviceList(parent walk.Container, onSelect func(int)) (*deviceList, error) {
	list, err := walk.NewListBoxWithStyle(parent, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS|win.LBS_NOTIFY)
	if err != nil {
		return nil, err
	}
	d := &deviceList{ListBox: list, parent: parent.Handle(), onSelect: onSelect}
	if kSubclass.Find() != nil {
		list.Dispose()
		return nil, fmt.Errorf("native list controls are unavailable")
	}
	if ok, _, err := kSubclass.Call(uintptr(d.parent), deviceListParentProc, uintptr(list.Handle()), 0); ok == 0 {
		list.Dispose()
		return nil, fmt.Errorf("initialize device list: %w", err)
	}
	deviceLists[list.Handle()] = d
	if ok, _, err := kSubclass.Call(uintptr(list.Handle()), deviceListProc, 1, 0); ok == 0 {
		delete(deviceLists, list.Handle())
		kRemoveSubclass.Call(uintptr(d.parent), deviceListParentProc, uintptr(list.Handle()))
		list.Dispose()
		return nil, fmt.Errorf("initialize device list rows: %w", err)
	}
	if !kHighContrast() {
		d.listBrush, _, _ = kCreateBrush.Call(uintptr(kCard))
		win.SetWindowTheme(list.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	style := win.GetWindowLong(list.Handle(), win.GWL_STYLE)
	win.SetWindowLong(list.Handle(), win.GWL_STYLE, style&^win.WS_BORDER&^win.WS_HSCROLL)
	win.SetWindowPos(list.Handle(), 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
	list.CurrentIndexChanged().Attach(func() {
		if d.onSelect != nil {
			d.onSelect(list.CurrentIndex())
		}
	})
	list.Disposing().Attach(func() {
		delete(deviceLists, list.Handle())
		kRemoveSubclass.Call(uintptr(list.Handle()), deviceListProc, 1)
		kRemoveSubclass.Call(uintptr(d.parent), deviceListParentProc, uintptr(list.Handle()))
		if d.listBrush != 0 {
			win.DeleteObject(win.HGDIOBJ(d.listBrush))
		}
		if d.mono != 0 {
			win.DeleteObject(win.HGDIOBJ(d.mono))
		}
	})
	return d, nil
}

func (d *deviceList) SetRows(rows []deviceRow) {
	sameNames := len(d.rows) == len(rows)
	if sameNames {
		for i := range rows {
			if d.rows[i].Config.Name != rows[i].Config.Name {
				sameNames = false
				break
			}
		}
	}
	d.rows = rows
	if !sameNames {
		items := make([]string, len(rows))
		for i, row := range rows {
			items[i] = row.Config.Name
		}
		d.SetModel(items)
	}
	win.SendMessage(d.Handle(), win.LB_SETITEMHEIGHT, 0, uintptr(d.rowHeight()))
	d.Invalidate()
}

func (d *deviceList) SelectID(id int) {
	for i, row := range d.rows {
		if row.Config.ID == id {
			d.SetCurrentIndex(i)
			visible := max(1, d.ClientBoundsPixels().Height/max(1, d.rowHeight()))
			top := min(max(0, i-visible+1), max(0, len(d.rows)-visible))
			win.SendMessage(d.Handle(), win.LB_SETTOPINDEX, uintptr(top), 0)
			return
		}
	}
}

func (d *deviceList) Count() int {
	return len(d.rows)
}

func (d *deviceList) SelectedID() int {
	i := d.CurrentIndex()
	if i < 0 || i >= len(d.rows) {
		return 0
	}
	return d.rows[i].Config.ID
}

// Walk's ListBox never publishes SizeChanged: its WndProc forwards
// WM_WINDOWPOSCHANGED straight to the native control. Repaint the owner-drawn
// rows here, after the control has updated its bounds, like the exit list does.
func deviceListWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	if msg == win.WM_WINDOWPOSCHANGED && (*win.WINDOWPOS)(unsafe.Pointer(lp)).Flags&win.SWP_NOSIZE == 0 {
		result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
		if deviceLists[win.HWND(hwnd)] != nil {
			win.RedrawWindow(win.HWND(hwnd), nil, 0, win.RDW_INVALIDATE|win.RDW_ERASE|win.RDW_UPDATENOW)
		}
		return result
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func deviceListParent(hwnd, msg, wp, lp, listID, _ uintptr) uintptr {
	if msg == win.WM_DRAWITEM && lp != 0 {
		dis := (*win.DRAWITEMSTRUCT)(unsafe.Pointer(lp))
		if uintptr(dis.HwndItem) == listID {
			if d := deviceLists[win.HWND(listID)]; d != nil {
				d.draw(dis)
				return 1
			}
		}
	}
	if msg == win.WM_CTLCOLORLISTBOX && lp == listID && !kHighContrast() {
		if d := deviceLists[win.HWND(listID)]; d != nil && d.listBrush != 0 {
			return d.listBrush
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func (d *deviceList) rowHeight() int { return d.IntFrom96DPI(58) }

func (d *deviceList) monoFont() win.HFONT {
	if d.mono != 0 {
		return d.mono
	}
	lf := win.LOGFONT{LfHeight: int32(-d.IntFrom96DPI(12)), LfWeight: 400, LfCharSet: 1, LfQuality: 5}
	copy(lf.LfFaceName[:], windows.StringToUTF16("Consolas"))
	d.mono = win.CreateFontIndirect(&lf)
	return d.mono
}

func (d *deviceList) draw(dis *win.DRAWITEMSTRUCT) {
	r := dis.RcItem
	dc := dis.HDC
	if dis.ItemID < 0 || int(dis.ItemID) >= len(d.rows) {
		kFill(dc, r, kCard)
		return
	}
	row := d.rows[dis.ItemID]
	selected := dis.ItemState&win.ODS_SELECTED != 0
	bg := kCard
	if selected {
		bg = 0x3a3a3a
	}
	if kHighContrast() {
		bg = walk.Color(win.GetSysColor(win.COLOR_WINDOW))
	}
	kFill(dc, r, bg)
	dp := func(n int) int32 { return int32(d.IntFrom96DPI(n)) }
	if selected && !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left, Right: r.Left + dp(3), Top: r.Top + dp(4), Bottom: r.Bottom - dp(4)}, kAccent)
	}
	if !kHighContrast() {
		kFill(dc, win.RECT{Left: r.Left, Right: r.Right, Top: r.Bottom - 1, Bottom: r.Bottom}, kCardStroke)
	}

	font := win.SendMessage(d.Handle(), win.WM_GETFONT, 0, 0)
	if font != 0 {
		old := win.SelectObject(dc, win.HGDIOBJ(font))
		defer win.SelectObject(dc, old)
	}
	win.SetBkMode(dc, win.TRANSPARENT)
	text := func(s string, box win.RECT, color walk.Color, align uint32) {
		win.SetTextColor(dc, win.COLORREF(color))
		win.DrawTextEx(dc, windows.StringToUTF16Ptr(s), -1, &box, align|win.DT_VCENTER|win.DT_SINGLELINE|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	}

	enabled := row.Config.Enabled
	nameColor, metaColor := kText, kMuted
	offColor := walk.Color(0x8a8a8a)
	if !enabled {
		nameColor, metaColor = 0x7d7d7d, 0x6b6b6b
	}
	if kHighContrast() {
		nameColor = walk.Color(win.GetSysColor(win.COLOR_WINDOWTEXT))
		metaColor, offColor = nameColor, nameColor
	}

	left, right := r.Left+dp(16), r.Right-dp(16)
	title := ktext("No name", "Без имени")
	if row.Config.Name != "" {
		title = row.Config.Name
	}
	nameBox := win.RECT{Left: left, Top: r.Top + dp(5), Right: right - dp(190), Bottom: r.Top + dp(27)}
	text(title, nameBox, nameColor, win.DT_LEFT)
	if row.ThisPC {
		measure := win.RECT{Right: dp(420), Bottom: dp(30)}
		win.DrawTextEx(dc, windows.StringToUTF16Ptr(title), -1, &measure, win.DT_CALCRECT|win.DT_SINGLELINE|win.DT_NOPREFIX, nil)
		tagLeft := left + (measure.Right - measure.Left) + dp(8)
		if tagLeft < nameBox.Right-dp(40) {
			text(ktext("This PC", "Этот ПК"), win.RECT{Left: tagLeft, Top: nameBox.Top, Right: nameBox.Right, Bottom: nameBox.Bottom}, kGreen, win.DT_LEFT)
		}
	}

	mono := d.monoFont()
	var oldMono win.HGDIOBJ
	if mono != 0 {
		oldMono = win.SelectObject(dc, win.HGDIOBJ(mono))
	}
	traffic := fmt.Sprintf("↓ %s   ↑ %s", transferText(row.Config.RX), transferText(row.Config.TX))
	text(traffic, win.RECT{Left: left, Top: nameBox.Top, Right: right, Bottom: nameBox.Bottom}, metaColor, win.DT_RIGHT)

	detail := row.Config.IP
	if row.Config.RemoteIP != "" {
		if detail != "" {
			detail += " · "
		}
		detail += row.Config.RemoteIP
	}
	if detail == "" {
		detail = "—"
	}
	detailBox := win.RECT{Left: left, Top: r.Top + dp(28), Right: right - dp(170), Bottom: r.Top + dp(50)}
	text(detail, detailBox, metaColor, win.DT_LEFT)

	trailing, trailingColor := deviceHandshakeText(row.Config.Handshake), metaColor
	if !enabled {
		trailing, trailingColor = ktext("Disabled", "Отключено"), offColor
	}
	text(trailing, win.RECT{Left: right - dp(170), Top: detailBox.Top, Right: right, Bottom: detailBox.Bottom}, trailingColor, win.DT_RIGHT)
	if oldMono != 0 {
		win.SelectObject(dc, oldMono)
	}
}
