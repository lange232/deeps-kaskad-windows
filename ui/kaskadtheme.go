package ui

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	kBackground walk.Color = 0x161616
	kSurface    walk.Color = 0x242424
	kCard       walk.Color = 0x2e2e2e
	kCardStroke walk.Color = 0x464646
	kText       walk.Color = 0xf2f2f2
	kMuted      walk.Color = 0xb8b8b8
	kAccent     walk.Color = 0x83b2fa // COLORREF is BGR.
	kGreen      walk.Color = 0x8bb56d
	kBlue       walk.Color = 0xf7b87d // #7db8f7, active and pinned exits
	kWarn       walk.Color = 0x78a4ff // #ffa478, degraded exit
	kDown       walk.Color = 0x7966cf // #cf6679, unavailable exit

	kSidebarConnected    walk.Color = 0x78ef48 // #48ef78
	kSidebarDisconnected walk.Color = 0x9c9c9c
)

var (
	kRussian      = sync.OnceValue(l18n.IsRussian)
	kHighContrast = sync.OnceValue(func() bool {
		hc := win.HIGHCONTRAST{}
		hc.CbSize = uint32(unsafe.Sizeof(hc))
		return win.SystemParametersInfo(0x0042, hc.CbSize, unsafe.Pointer(&hc), 0) && hc.DwFlags&1 != 0
	})
)

func ktext(en, ru string) string {
	if kRussian() {
		return ru
	}
	return en
}

type kaskadUI struct{ err error }

func (b *kaskadUI) frame(parent walk.Container, color walk.Color) (c *walk.Composite) {
	if b.err == nil {
		c, b.err = walk.NewComposite(parent)
		if b.err == nil {
			b.surface(c, color)
		}
	}
	return
}

// A card's outer frame is a one-pixel outline; the child is inset by that
// pixel. Cards are deliberately rectangular, matching the rest of the shell.
func (b *kaskadUI) cardFrame(parent walk.Container) *walk.Composite {
	card := b.frame(parent, kCardStroke)
	if b.err == nil {
		card.SetLayout(newKaskadLayout(kCardInset))
	}
	return card
}

func (b *kaskadUI) surface(w walk.Window, color walk.Color) {
	if b.err != nil || kHighContrast() {
		return
	}
	brush, err := walk.NewSolidColorBrush(color)
	if err != nil {
		b.err = err
		return
	}
	w.SetBackground(brush)
	w.Disposing().Attach(brush.Dispose)
}

func (b *kaskadUI) column(parent walk.Container, pad int, color walk.Color) (c *walk.Composite) {
	if c = b.frame(parent, color); b.err == nil {
		layout := walk.NewVBoxLayout()
		layout.SetMargins(walk.Margins{HNear: pad, VNear: pad, HFar: pad, VFar: pad})
		layout.SetSpacing(7)
		layout.SetAlignment(walk.AlignHNearVNear)
		c.SetLayout(layout)
	}
	return
}

func (b *kaskadUI) row(parent walk.Container) (c *walk.Composite) {
	if b.err == nil {
		c, b.err = kaskadRow(parent)
		if b.err == nil {
			c.Layout().(*walk.BoxLayout).SetAlignment(walk.AlignHNearVCenter)
		}
	}
	return
}

var (
	kaskadDialogProc    uintptr
	kaskadDialogBrushes = make(map[win.HWND]uintptr)
)

func init() {
	kaskadDialogProc = windows.NewCallback(kaskadDialogWndProc)
}

// styleKaskadDialog makes native checkboxes readable on the dark dialogs:
// their text follows WM_CTLCOLORBTN, so it must be set explicitly.
func styleKaskadDialog(dlg *walk.Dialog) {
	if dlg == nil || kHighContrast() || kSubclass.Find() != nil {
		return
	}
	hwnd := dlg.Handle()
	if ok, _, _ := kSubclass.Call(uintptr(hwnd), kaskadDialogProc, 1, 0); ok == 0 {
		return
	}
	if brush, _, _ := kCreateBrush.Call(uintptr(kBackground)); brush != 0 {
		kaskadDialogBrushes[hwnd] = brush
	}
	dlg.Disposing().Attach(func() {
		kRemoveSubclass.Call(uintptr(hwnd), kaskadDialogProc, 1)
		if brush := kaskadDialogBrushes[hwnd]; brush != 0 {
			win.DeleteObject(win.HGDIOBJ(brush))
		}
		delete(kaskadDialogBrushes, hwnd)
	})
}

// styleKaskadCheckBox makes a native checkbox readable on a dark surface.
// WM_CTLCOLORBTN is sent to the checkbox's immediate parent, not to the
// dialog, so the parent window gets the colour handler.
func styleKaskadCheckBox(check *walk.CheckBox) {
	if check == nil || kHighContrast() || kSubclass.Find() != nil {
		return
	}
	win.SetWindowTheme(check.Handle(), windows.StringToUTF16Ptr(" "), windows.StringToUTF16Ptr(" "))
	parent := check.Parent()
	if parent == nil {
		return
	}
	hwnd := parent.Handle()
	if _, ok := kaskadDialogBrushes[hwnd]; ok {
		return
	}
	brush, _, _ := kCreateBrush.Call(uintptr(kBackground))
	if brush == 0 {
		return
	}
	kaskadDialogBrushes[hwnd] = brush
	if ok, _, _ := kSubclass.Call(uintptr(hwnd), kaskadDialogProc, 1, 0); ok == 0 {
		win.DeleteObject(win.HGDIOBJ(brush))
		delete(kaskadDialogBrushes, hwnd)
		return
	}
	parent.Disposing().Attach(func() {
		kRemoveSubclass.Call(uintptr(hwnd), kaskadDialogProc, 1)
		if brush := kaskadDialogBrushes[hwnd]; brush != 0 {
			win.DeleteObject(win.HGDIOBJ(brush))
		}
		delete(kaskadDialogBrushes, hwnd)
	})
}

func kaskadDialogWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	if msg == win.WM_CTLCOLORBTN || msg == win.WM_CTLCOLORSTATIC {
		dc := win.HDC(wp)
		win.SetTextColor(dc, win.COLORREF(kText))
		if brush := kaskadDialogBrushes[win.HWND(hwnd)]; brush != 0 {
			win.SetBkColor(dc, win.COLORREF(kBackground))
			return brush
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func (b *kaskadUI) scroll(parent walk.Container, color walk.Color) *walk.ScrollView {
	if b.err != nil {
		return nil
	}
	view, err := walk.NewScrollView(parent)
	if err != nil {
		b.err = err
		return nil
	}
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 10, VNear: 8, HFar: 10, VFar: 8})
	layout.SetSpacing(2)
	view.SetLayout(layout)
	b.surface(view, color)
	if !kHighContrast() {
		win.SetWindowTheme(view.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	return view
}

func (b *kaskadUI) spacer(parent walk.Container) {
	if b.err == nil {
		_, b.err = walk.NewVSpacer(parent)
	}
}

func (b *kaskadUI) label(parent walk.Container, text string, color walk.Color, points int) (l *walk.TextLabel) {
	return b.textLabel(parent, text, color, points, 0)
}

func (b *kaskadUI) textLabel(parent walk.Container, text string, color walk.Color, points int, style uint32) (l *walk.TextLabel) {
	if b.err != nil {
		return
	}
	if l, b.err = walk.NewTextLabelWithStyle(parent, style); b.err == nil {
		l.SetText(text)
		kLabelColor(l, color)
		if points > 0 {
			font, err := walk.NewFont("Segoe UI", points, walk.FontBold)
			if err == nil {
				l.SetFont(font)
			}
		}
	}
	return
}

func kLabelColor(label *walk.TextLabel, color walk.Color) {
	if !kHighContrast() {
		label.SetTextColor(color)
	}
}

func (b *kaskadUI) input(parent walk.Container) (input *walk.LineEdit) {
	if b.err != nil {
		return
	}
	if kHighContrast() {
		input, b.err = walk.NewLineEdit(parent)
		if b.err == nil {
			input.SetMinMaxSize(walk.Size{Height: 28}, walk.Size{})
		}
		return
	}
	frame := b.cardFrame(parent)
	fill := b.frame(frame, kBackground)
	if b.err == nil {
		frame.SetMinMaxSize(walk.Size{Height: 31}, walk.Size{Height: 31})
		fill.SetLayout(newKaskadLayout(kInputText))
		input, b.err = walk.NewLineEdit(fill)
	}
	if b.err == nil {
		input.SetMinMaxSize(walk.Size{Height: 28}, walk.Size{})
		input.SetTextColor(kText)
		b.surface(input, kBackground)
		h := input.Handle()
		ex := win.GetWindowLong(h, win.GWL_EXSTYLE)
		win.SetWindowLong(h, win.GWL_EXSTYLE, ex&^win.WS_EX_CLIENTEDGE)
		win.SetWindowPos(h, 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
		normal := frame.Background()
		focus, err := walk.NewSolidColorBrush(kAccent)
		if err == nil {
			frame.Disposing().Attach(focus.Dispose)
			input.Property("Focused").Changed().Attach(func() {
				if input.Focused() {
					frame.SetBackground(focus)
				} else {
					frame.SetBackground(normal)
				}
			})
		}
	}
	return
}

func (b *kaskadUI) combo(parent walk.Container) (combo *walk.ComboBox) {
	if b.err == nil {
		combo, b.err = walk.NewComboBox(parent)
	}
	return
}

func (b *kaskadUI) button(parent walk.Container, text string, primary bool, run func()) (button *walk.PushButton) {
	if b.err != nil {
		return
	}
	if button, b.err = kaskadButton(parent, text, run); b.err == nil {
		button.SetMinMaxSize(walk.Size{Height: 34}, walk.Size{})
		styleKaskadButton(parent, button, primary)
	}
	return
}

const (
	kButtonExits uintptr = iota + 5
	kButtonSubnets
	kButtonApps
	kButtonSave
	kButtonQuietCard
	kButtonTabOff
	kButtonTabOn
	kButtonSidebarOff
	kButtonSidebarOn
	kButtonLink
	kButtonCabinetRow
	kButtonSubnetOff
	kButtonSubnetOn
	kButtonToggleOff
	kButtonToggleOn
	kButtonAppEdit
	kButtonAppTrash
	kButtonHomeTitle
)

var sidebarTunnelStates = make(map[win.HWND]manager.TunnelState)

type cabinetRowView struct {
	name, meta, state string
	stateColor        walk.Color
	last              bool
}

var kaskadCabinetRowViews = make(map[win.HWND]cabinetRowView)

func styleSidebarTunnel(button *walk.PushButton, state manager.TunnelState) {
	hwnd := button.Handle()
	sidebarTunnelStates[hwnd] = state
	styleKaskadButtonMode(button.Parent(), button, kButtonSidebarOff)
	button.Disposing().Attach(func() { delete(sidebarTunnelStates, hwnd) })
}

func updateSidebarTunnelState(button *walk.PushButton, state manager.TunnelState) {
	hwnd := button.Handle()
	if previous, shown := sidebarTunnelStates[hwnd]; shown && previous == state {
		return
	}
	sidebarTunnelStates[hwnd] = state
	button.Invalidate()
}

func markSidebarTunnel(button *walk.PushButton, selected bool) {
	ref := kButtonSidebarOff
	if selected {
		ref = kButtonSidebarOn
	}
	styleKaskadButtonMode(button.Parent(), button, ref)
	button.Invalidate()
}

func (b *kaskadUI) settingsRow(parent walk.Container, text string, icon uintptr, run func()) *walk.PushButton {
	button := b.button(parent, text, false, run)
	if b.err == nil {
		styleKaskadButtonMode(parent, button, icon)
		button.SetMinMaxSize(walk.Size{Height: 38}, walk.Size{})
	}
	return button
}

// Keep native button behavior for keyboard and assistive technology; replace only drawing.
var (
	kComctl         = windows.NewLazySystemDLL("comctl32.dll")
	kSubclass       = kComctl.NewProc("SetWindowSubclass")
	kRemoveSubclass = kComctl.NewProc("RemoveWindowSubclass")
	kDefSubclass    = kComctl.NewProc("DefSubclassProc")
	kButtonDraw     uintptr
	kGdi            = windows.NewLazySystemDLL("gdi32.dll")
	kCreateBrush    = kGdi.NewProc("CreateSolidBrush")
	kCreatePen      = kGdi.NewProc("CreatePen")
	kUser32         = windows.NewLazySystemDLL("user32.dll")
	kFillRect       = kUser32.NewProc("FillRect")
)

func init() {
	kButtonDraw = windows.NewCallback(drawKaskadButton)
}

func styleKaskadButton(parent walk.Container, button *walk.PushButton, primary bool) {
	if kHighContrast() || kSubclass.Find() != nil {
		return
	}
	var ref uintptr
	if primary {
		ref = 1
	}
	styleKaskadButtonMode(parent, button, ref)
	button.Disposing().Attach(func() { kRemoveSubclass.Call(uintptr(parent.Handle()), kButtonDraw, uintptr(button.Handle())) })
}

func styleKaskadButtonMode(parent walk.Container, button *walk.PushButton, ref uintptr) {
	if kHighContrast() || kSubclass.Find() != nil {
		return
	}
	id := uintptr(button.Handle())
	if result, _, _ := kSubclass.Call(uintptr(parent.Handle()), kButtonDraw, id, ref); result != 0 {
		hwnd := button.Handle()
		style := win.GetWindowLong(hwnd, win.GWL_STYLE)
		win.SetWindowLong(hwnd, win.GWL_STYLE, style&^0xf|win.BS_OWNERDRAW)
	}
}

func markAdvancedTab(button *walk.PushButton, selected bool) {
	if kSubclass.Find() != nil {
		return
	}
	ref := uintptr(kButtonTabOff)
	if selected {
		ref = kButtonTabOn
	}
	kSubclass.Call(uintptr(button.Parent().Handle()), kButtonDraw, uintptr(button.Handle()), ref)
	button.Invalidate()
}

func markKaskadNavigation(button *walk.PushButton, selected bool) {
	if kSubclass.Find() != nil {
		return
	}
	ref := uintptr(2)
	if selected {
		ref = 3
	}
	kSubclass.Call(uintptr(button.Parent().Handle()), kButtonDraw, uintptr(button.Handle()), ref)
	button.Invalidate()
}

func drawKaskadButton(hwnd, msg, wp, lp, id, primary uintptr) uintptr {
	if msg == win.WM_NCDESTROY {
		kRemoveSubclass.Call(hwnd, kButtonDraw, id)
	}
	if msg == win.WM_DRAWITEM && lp != 0 {
		draw := (*win.DRAWITEMSTRUCT)(unsafe.Pointer(lp))
		if uintptr(draw.HwndItem) == id {
			fg, bg := kText, kCard
			isPrimary := primary == 1 || primary == kButtonSave
			if isPrimary {
				fg, bg = kBackground, kAccent
			}
			if primary == kButtonLink {
				fg, bg = kMuted, kSurface
			}
			if primary == 2 || primary == 3 {
				bg = kBackground
				if primary == 3 {
					fg, bg = kAccent, kCard
				}
			}
			if primary == kButtonTabOff || primary == kButtonTabOn {
				fg, bg = kMuted, kSurface
				if primary == kButtonTabOn {
					fg, bg = kAccent, kCard
				}
			}
			if primary == kButtonSidebarOff || primary == kButtonSidebarOn {
				fg, bg = kMuted, kBackground
				if primary == kButtonSidebarOn {
					fg, bg = kAccent, kCard
				}
			}
			switch {
			case draw.ItemState&win.ODS_DISABLED != 0 || !win.IsWindowEnabled(draw.HwndItem):
				fg = 0x969696
				if isPrimary {
					bg = 0x363636
				}
			case draw.ItemState&1 != 0: // ODS_SELECTED (button pressed)
				bg = 0x494949
				if isPrimary {
					bg = 0x72a0e6
				}
			}
			rect := draw.RcItem
			gap := max(int32(9), (rect.Bottom-rect.Top)/3)
			curve := max(int32(12), (rect.Bottom-rect.Top)/2)
			switch primary {
			case 1, kButtonQuietCard:
				kRoundedButton(draw.HDC, rect, kCard, bg, curve)
			case kButtonSave, 0, kButtonTabOff, kButtonTabOn:
				kRoundedButton(draw.HDC, rect, kSurface, bg, curve)
			case kButtonLink:
				kFill(draw.HDC, rect, kSurface)
			case kButtonToggleOff, kButtonToggleOn, kButtonAppEdit, kButtonAppTrash:
				kFill(draw.HDC, rect, kCard)
			case kButtonSidebarOff, kButtonSidebarOn:
				kRoundedButton(draw.HDC, rect, kBackground, bg, curve)
			case 3:
				kRoundedButton(draw.HDC, rect, kBackground, bg, curve)
			default:
				kFill(draw.HDC, rect, bg)
			}
			if primary == 3 || primary == kButtonTabOn || primary == kButtonSidebarOn {
				marker := rect
				marker.Left += 1
				marker.Right = marker.Left + 3
				marker.Top += gap / 2
				marker.Bottom -= gap / 2
				kFill(draw.HDC, marker, kAccent)
			}
			font := win.SendMessage(draw.HwndItem, win.WM_GETFONT, 0, 0)
			if font != 0 {
				old := win.SelectObject(draw.HDC, win.HGDIOBJ(font))
				defer win.SelectObject(draw.HDC, old)
			}
			win.SetBkMode(draw.HDC, win.TRANSPARENT)
			win.SetTextColor(draw.HDC, win.COLORREF(fg))
			var text [256]uint16
			win.SendMessage(draw.HwndItem, win.WM_GETTEXT, uintptr(len(text)), uintptr(unsafe.Pointer(&text[0])))
			flags := uint32(win.DT_VCENTER | win.DT_SINGLELINE | win.DT_END_ELLIPSIS)
			textRect := rect
			switch primary {
			case 2, 3, kButtonSidebarOff, kButtonSidebarOn:
				textRect.Left += gap
				if state, shown := sidebarTunnelStates[draw.HwndItem]; shown {
					dot, filled := kSidebarDisconnected, false
					switch state {
					case manager.TunnelStarted:
						dot, filled = kSidebarConnected, true
					case manager.TunnelStarting, manager.TunnelStopping:
						dot, filled = kAccent, true
					}
					height := rect.Bottom - rect.Top
					radius := max(int32(4), (height*4+15)/30)
					x, y := textRect.Left+radius/2, (rect.Top+rect.Bottom)/2
					// Keep the full fill area and let the hollow marker convey off without color.
					oldPen := win.SelectObject(draw.HDC, win.GetStockObject(win.NULL_PEN))
					kDot(draw.HDC, x, y, radius, dot)
					if !filled {
						kDot(draw.HDC, x, y, radius-max(1, radius/3), bg)
					}
					win.SelectObject(draw.HDC, oldPen)
					textRect.Left = x + 2*radius + 1
				}
				win.DrawTextEx(draw.HDC, &text[0], -1, &textRect, flags|win.DT_LEFT, nil)
			case kButtonExits, kButtonSubnets, kButtonApps:
				label, detail, _ := strings.Cut(windows.UTF16ToString(text[:]), "\t")
				radius := max(int32(7), (rect.Bottom-rect.Top)/5)
				kSettingsIcon(draw.HDC, primary, rect.Left+gap+radius, (rect.Top+rect.Bottom)/2, radius)
				textRect.Left += 2*gap + 2*radius
				textRect.Right -= gap
				titleRect := textRect
				titleRect.Right -= (textRect.Right - textRect.Left) * 2 / 5
				win.DrawTextEx(draw.HDC, windows.StringToUTF16Ptr(label), -1, &titleRect, flags|win.DT_LEFT, nil)
				detailRect := textRect
				detailRect.Left = titleRect.Right
				win.SetTextColor(draw.HDC, win.COLORREF(kMuted))
				win.DrawTextEx(draw.HDC, windows.StringToUTF16Ptr(strings.TrimSpace(detail+"   ›")), -1, &detailRect, flags|win.DT_RIGHT, nil)
			case kButtonLink:
				win.DrawTextEx(draw.HDC, &text[0], -1, &textRect, flags|win.DT_RIGHT, nil)
			case kButtonHomeTitle:
				win.DrawTextEx(draw.HDC, &text[0], -1, &textRect, flags|win.DT_LEFT|win.DT_NOPREFIX, nil)
			case kButtonCabinetRow, kButtonSubnetOff, kButtonSubnetOn:
				drawCabinetRow(draw, primary, fg, flags|win.DT_NOPREFIX)
			case kButtonToggleOff, kButtonToggleOn:
				dp := func(n int32) int32 { return max(1, n*(rect.Bottom-rect.Top)/24) }
				x, y := (rect.Left+rect.Right)/2, (rect.Top+rect.Bottom)/2
				track := win.RECT{Left: x - dp(21), Right: x + dp(21), Top: y - dp(9), Bottom: y + dp(9)}
				drawKaskadToggle(draw.HDC, track, primary == kButtonToggleOn, fg == 0x969696, dp)
			case kButtonAppEdit, kButtonAppTrash:
				win.DrawTextEx(draw.HDC, &text[0], -1, &rect, flags|win.DT_CENTER, nil)
			default:
				win.DrawTextEx(draw.HDC, &text[0], -1, &rect, flags|win.DT_CENTER, nil)
			}
			if draw.ItemState&win.ODS_FOCUS != 0 && draw.ItemState&0x0200 == 0 { // ODS_NOFOCUSRECT
				rect.Left += 2
				rect.Top += 2
				rect.Right -= 2
				rect.Bottom -= 2
				win.DrawFocusRect(draw.HDC, &rect)
			}
			return 1
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}

func drawCabinetRow(draw *win.DRAWITEMSTRUCT, mode uintptr, fg walk.Color, flags uint32) {
	view := kaskadCabinetRowViews[draw.HwndItem]
	dc, rect := draw.HDC, draw.RcItem
	isSubnet := mode == kButtonSubnetOff || mode == kButtonSubnetOn
	height := rect.Bottom - rect.Top
	px := func(n int32) int32 { return max(1, n*height/cabinetRowHeight) }
	cy := (rect.Top + rect.Bottom) / 2
	left, right := rect.Left+px(16), rect.Right-px(16)
	if isSubnet {
		right -= px(174)
		state := win.RECT{Left: right + px(8), Right: rect.Right - px(68), Top: rect.Top, Bottom: rect.Bottom}
		win.SetTextColor(dc, win.COLORREF(view.stateColor))
		win.DrawTextEx(dc, windows.StringToUTF16Ptr(view.state), -1, &state, flags|win.DT_RIGHT, nil)

		track := win.RECT{Left: rect.Right - px(57), Right: rect.Right - px(15), Top: cy - px(9), Bottom: cy + px(9)}
		drawKaskadToggle(dc, track, mode == kButtonSubnetOn, fg == 0x969696, px)
	}
	detail := left + min(px(180), (right-left)*2/5)
	name := win.RECT{Left: left, Right: detail - px(8), Top: rect.Top, Bottom: rect.Bottom}
	win.SetTextColor(dc, win.COLORREF(fg))
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(view.name), -1, &name, flags|win.DT_LEFT, nil)
	meta := win.RECT{Left: detail, Right: right, Top: rect.Top, Bottom: rect.Bottom}
	win.SetTextColor(dc, win.COLORREF(kMuted))
	win.DrawTextEx(dc, windows.StringToUTF16Ptr(view.meta), -1, &meta, flags|win.DT_LEFT, nil)
	if !view.last {
		kFill(dc, win.RECT{Left: rect.Left, Right: rect.Right, Top: rect.Bottom - 1, Bottom: rect.Bottom}, kCardStroke)
	}
}

func drawKaskadToggle(dc win.HDC, track win.RECT, on, disabled bool, dp func(int32) int32) {
	bg, outline, thumb := walk.Color(0x383838), walk.Color(0x696969), kMuted
	x, y := track.Left+dp(4), (track.Top+track.Bottom)/2
	if on {
		bg, outline, thumb = 0x375434, kGreen, kGreen
		x = track.Right - dp(19)
	}
	if disabled {
		bg, outline, thumb = 0x323232, 0x505050, 0x777777
	}
	kFill(dc, track, bg)
	kRoundedOutline(dc, track, 0, outline)
	kFill(dc, win.RECT{Left: x, Right: x + dp(15), Top: y - dp(6), Bottom: y + dp(6)}, thumb)
}

func kFill(dc win.HDC, r win.RECT, color walk.Color) {
	brush, _, _ := kCreateBrush.Call(uintptr(color))
	kFillRect.Call(uintptr(dc), uintptr(unsafe.Pointer(&r)), brush)
	win.DeleteObject(win.HGDIOBJ(brush))
}

func kRoundedButton(dc win.HDC, r win.RECT, _ walk.Color, color walk.Color, _ int32) {
	kFill(dc, r, color)
}

func kDot(dc win.HDC, x, y, radius int32, color walk.Color) {
	brush, _, _ := kCreateBrush.Call(uintptr(color))
	old := win.SelectObject(dc, win.HGDIOBJ(brush))
	win.Ellipse(dc, x-radius, y-radius, x+radius+1, y+radius+1)
	win.SelectObject(dc, old)
	win.DeleteObject(win.HGDIOBJ(brush))
}

func kRoundedOutline(dc win.HDC, r win.RECT, _ int32, color walk.Color) {
	pen, _, _ := kCreatePen.Call(0, 1, uintptr(color))
	oldPen := win.SelectObject(dc, win.HGDIOBJ(pen))
	oldBrush := win.SelectObject(dc, win.GetStockObject(win.HOLLOW_BRUSH))
	win.Rectangle_(dc, r.Left, r.Top, r.Right, r.Bottom)
	win.SelectObject(dc, oldBrush)
	win.SelectObject(dc, oldPen)
	win.DeleteObject(win.HGDIOBJ(pen))
}

func kSettingsIcon(dc win.HDC, icon uintptr, x, y, r int32) {
	pen, _, _ := kCreatePen.Call(0, uintptr(max(1, r/6)), uintptr(kMuted))
	oldPen := win.SelectObject(dc, win.HGDIOBJ(pen))
	oldBrush := win.SelectObject(dc, win.GetStockObject(win.HOLLOW_BRUSH))
	line := func(x1, y1, x2, y2 int32) {
		win.MoveToEx(dc, int(x+x1), int(y+y1), nil)
		win.LineTo(dc, x+x2, y+y2)
	}
	switch icon {
	case kButtonExits:
		win.Ellipse(dc, x-r, y-r, x+r+1, y+r+1)
		win.Ellipse(dc, x-r/2, y-r, x+r/2+1, y+r+1)
		line(-r, 0, r, 0)
	case kButtonSubnets:
		win.Rectangle_(dc, x-r/3, y-r, x+r/3+1, y-r/3+1)
		line(0, -r/3, 0, r)
		line(-r, r/3, r+1, r/3)
		line(-r, r/3, -r, r)
		line(r, r/3, r, r)
	case kButtonApps:
		win.RoundRect(dc, x-r, y-r+1, x+r+1, y+r, 4, 4)
		line(-r, -r/3, r, -r/3)
	}
	win.SelectObject(dc, oldBrush)
	win.SelectObject(dc, oldPen)
	win.DeleteObject(win.HGDIOBJ(pen))
}

func enableKaskadTitleBar(w walk.Window) {
	if !kHighContrast() {
		proc := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
		if proc.Find() == nil {
			dark := uint32(1)
			proc.Call(uintptr(w.Handle()), 20, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
		}
	}
}

func transferText(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n) / 1024
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		if v < 1024 || unit == "EiB" {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
		v /= 1024
	}
	return ""
}
