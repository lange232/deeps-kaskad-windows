package ui

import (
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// kaskadPageView is a vertically scrolling page. Walk's ScrollView keeps a
// grown content width after the window shrinks and does not relayout its
// content reliably, so the page uses a plain composite with the standard
// walk layout and a native vertical scrollbar.
type kaskadPageView struct {
	*walk.Composite
	content *walk.Composite
	layout  *kaskadLayout
	offset  int
}

var kaskadPageViews = make(map[win.HWND]*kaskadPageView)
var kaskadPageViewProc uintptr

// kaskadPageRelayout lays out the content again after the scrollbar changes
// the client width or a resize clamps the scroll offset.
const kaskadPageRelayout = win.WM_APP + 44

func init() {
	kaskadPageViewProc = windows.NewCallback(kaskadPageViewWndProc)
}

func (b *kaskadUI) page(parent walk.Container) *kaskadPageView {
	if b.err != nil {
		return nil
	}
	view, err := walk.NewComposite(parent)
	if err != nil {
		b.err = err
		return nil
	}
	page := &kaskadPageView{Composite: view}
	page.layout = newKaskadLayout(kPageViewport)
	view.SetLayout(page.layout)
	b.surface(view, kSurface)
	content, err := walk.NewComposite(view)
	if err != nil {
		b.err = err
		return nil
	}
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 24, VNear: 18, HFar: 24, VFar: 18})
	layout.SetSpacing(6)
	layout.SetAlignment(walk.AlignHNearVNear)
	content.SetLayout(layout)
	b.surface(content, kSurface)
	page.content = content
	content.SizeChanged().Attach(page.updateScrollBar)
	view.SizeChanged().Attach(page.updateScrollBar)
	if kSubclass.Find() == nil {
		if ok, _, _ := kSubclass.Call(uintptr(view.Handle()), kaskadPageViewProc, 1, 0); ok != 0 {
			kaskadPageViews[view.Handle()] = page
		}
	}
	if !kHighContrast() {
		win.SetWindowTheme(view.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
	}
	style := win.GetWindowLong(view.Handle(), win.GWL_STYLE)
	win.SetWindowLong(view.Handle(), win.GWL_STYLE, style|win.WS_VSCROLL)
	win.SetWindowPos(view.Handle(), 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
	view.Disposing().Attach(func() {
		delete(kaskadPageViews, view.Handle())
		kRemoveSubclass.Call(uintptr(view.Handle()), kaskadPageViewProc, 1)
	})
	return page
}

func (p *kaskadPageView) maxOffset() int {
	if p.content == nil {
		return 0
	}
	content := p.content.SizePixels().Height
	client := p.ClientBoundsPixels().Height
	if content <= client {
		return 0
	}
	return content - client
}

func (p *kaskadPageView) setOffset(pos int) {
	pos = min(p.maxOffset(), max(0, pos))
	if pos == p.offset {
		return
	}
	p.offset = pos
	p.layout.offset = pos
	p.RequestLayout()
	p.updateScrollBar()
}

func (p *kaskadPageView) scrollBy(delta int) {
	p.setOffset(p.offset + delta)
}

func (p *kaskadPageView) updateScrollBar() {
	if p.content == nil {
		return
	}
	contentHeight := p.content.SizePixels().Height
	clientHeight := p.ClientBoundsPixels().Height
	offset := min(p.offset, max(0, contentHeight-clientHeight))
	clamped := offset != p.offset
	if clamped {
		p.offset = offset
		p.layout.offset = p.offset
	}
	var info win.SCROLLINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	info.FMask = win.SIF_RANGE | win.SIF_PAGE | win.SIF_POS
	info.NMin = 0
	info.NMax = int32(max(0, contentHeight-1))
	info.NPage = uint32(max(1, clientHeight))
	info.NPos = int32(p.offset)
	before := p.ClientBoundsPixels().Width
	win.SetScrollInfo(p.Handle(), win.SB_VERT, &info, true)
	if clamped || p.ClientBoundsPixels().Width != before {
		win.PostMessage(p.Handle(), kaskadPageRelayout, 0, 0)
	}
}

func (p *kaskadPageView) onVScroll(wParam uintptr) {
	var info win.SCROLLINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	info.FMask = win.SIF_ALL
	if !win.GetScrollInfo(p.Handle(), win.SB_VERT, &info) {
		return
	}
	pos := int(info.NPos)
	// Windows puts the command in the low word and a truncated thumb
	// position in the high word. Use SCROLLINFO for the full position.
	switch win.LOWORD(uint32(wParam)) {
	case win.SB_LINEUP:
		pos -= p.IntFrom96DPI(40)
	case win.SB_LINEDOWN:
		pos += p.IntFrom96DPI(40)
	case win.SB_PAGEUP:
		pos -= int(info.NPage)
	case win.SB_PAGEDOWN:
		pos += int(info.NPage)
	case win.SB_THUMBTRACK:
		pos = int(info.NTrackPos)
	case win.SB_TOP:
		pos = 0
	case win.SB_BOTTOM:
		pos = p.maxOffset()
	default:
		return
	}
	p.setOffset(pos)
}

func kaskadPageViewWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	if msg == kaskadPageRelayout {
		if page := kaskadPageViews[win.HWND(hwnd)]; page != nil {
			page.RequestLayout()
		}
		return 0
	}
	if page := kaskadPageViews[win.HWND(hwnd)]; page != nil {
		switch msg {
		case win.WM_VSCROLL:
			page.onVScroll(wp)
			return 0
		case win.WM_MOUSEWHEEL:
			delta := int(int16(win.HIWORD(uint32(wp))))
			page.scrollBy(-delta * page.IntFrom96DPI(48) / 120)
			return 0
		}
	}
	result, _, _ := kDefSubclass.Call(hwnd, msg, wp, lp)
	return result
}
