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
	onSelect  func(index int)
}

var deviceLists = make(map[win.HWND]*deviceList)
var deviceListParentProc uintptr

func init() {
	deviceListParentProc = windows.NewCallback(deviceListParent)
}

func newDeviceList(parent walk.Container, onSelect func(int)) (*deviceList, error) {
	list, err := walk.NewListBoxWithStyle(parent, win.LBS_OWNERDRAWFIXED|win.LBS_HASSTRINGS|win.LBS_NOTIFY|win.LBS_NOINTEGRALHEIGHT)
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
	list.SizeChanged().Attach(func() {
		width := list.ClientBoundsPixels().Width
		if width > 0 {
			win.SendMessage(list.Handle(), 0x001E /* LB_SETCOLUMNWIDTH */, uintptr(width), 0)
		}
		list.Invalidate()
	})
	list.Disposing().Attach(func() {
		delete(deviceLists, list.Handle())
		kRemoveSubclass.Call(uintptr(d.parent), deviceListParentProc, uintptr(list.Handle()))
		if d.listBrush != 0 {
			win.DeleteObject(win.HGDIOBJ(d.listBrush))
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
		win.SendMessage(d.Handle(), win.LB_SETITEMHEIGHT, 0, uintptr(d.IntFrom96DPI(50)))
	}
	d.Invalidate()
}

func (d *deviceList) SelectID(id int) {
	for i, row := range d.rows {
		if row.Config.ID == id {
			d.SetCurrentIndex(i)
			visible := max(1, d.ClientBoundsPixels().Height/max(1, d.IntFrom96DPI(50)))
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

	status := ktext("Disabled", "Отключено")
	statusColor := kMuted
	statusBG := walk.Color(0x3a3a3a)
	if row.Config.Enabled {
		status = ktext("Enabled", "Включено")
		statusColor = kGreen
		statusBG = 0x23362b
	}
	chip := win.RECT{Left: r.Right - dp(106), Top: r.Top + dp(8), Right: r.Right - dp(14), Bottom: r.Top + dp(30)}
	if !kHighContrast() {
		kRoundedButton(dc, chip, bg, statusBG, 0)
	}
	text(status, chip, statusColor, win.DT_CENTER)
	if row.ThisPC {
		text(ktext("This PC", "Этот ПК"), win.RECT{Left: r.Right - dp(106), Top: r.Top + dp(31), Right: r.Right - dp(14), Bottom: r.Bottom - dp(4)}, kAccent, win.DT_RIGHT)
	}

	title := ktext("No name", "Без имени")
	if row.Config.Name != "" {
		title = row.Config.Name
	}
	text(title, win.RECT{Left: r.Left + dp(15), Top: r.Top + dp(4), Right: chip.Left - dp(8), Bottom: r.Top + dp(26)}, kText, win.DT_LEFT)
	detail := row.Config.IP
	if detail == "" {
		detail = "—"
	}
	if handshake := deviceHandshakeText(row.Config.Handshake); handshake != "" {
		detail += "  ·  " + handshake
	}
	if row.Config.RX != 0 || row.Config.TX != 0 {
		detail += fmt.Sprintf("  ·  ↓ %s  ↑ %s", transferText(row.Config.RX), transferText(row.Config.TX))
	}
	text(detail, win.RECT{Left: r.Left + dp(15), Top: r.Top + dp(25), Right: r.Right - dp(14), Bottom: r.Bottom - dp(4)}, kMuted, win.DT_LEFT)
}
