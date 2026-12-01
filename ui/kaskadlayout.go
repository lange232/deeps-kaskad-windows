package ui

import "github.com/lxn/walk"

type kaskadRegion int

const (
	kShell kaskadRegion = iota
	kSidebar
	kContent
	kDashboard
	kCardInset
	kInputText
	kAdvanced
	kAdvancedTunnels
	kDevices
	kPageViewport
	kCabinetRouteRow
	kCabinetRouteText
	kHomeSummary
	kHomeSummaryText
	kAppRow
)

// Keep using Walk's layout pipeline for child controls, but place these
// outer regions against the client edges rather than their preferred sizes.
type kaskadLayout struct {
	walk.Layout
	owner  walk.Container
	region kaskadRegion
	offset int // page scroll position in native pixels, owned by the UI thread
}

func newKaskadLayout(region kaskadRegion) *kaskadLayout {
	base := walk.NewVBoxLayout()
	base.SetMargins(walk.Margins{})
	base.SetSpacing(0)
	return &kaskadLayout{Layout: base, region: region}
}

func (l *kaskadLayout) Container() walk.Container { return l.owner }
func (l *kaskadLayout) SetContainer(c walk.Container) {
	l.owner = c
}

func (l *kaskadLayout) CreateLayoutItem(*walk.LayoutContext) walk.ContainerLayoutItem {
	return &kaskadLayoutItem{region: l.region, dpi: l.owner.DPI(), offset: l.offset}
}

type kaskadLayoutItem struct {
	walk.ContainerLayoutItemBase
	region kaskadRegion
	dpi    int
	offset int
}

func (l *kaskadLayoutItem) LayoutFlags() walk.LayoutFlags {
	return walk.GrowableHorz | walk.GrowableVert | walk.ShrinkableHorz | walk.ShrinkableVert
}

func (l *kaskadLayoutItem) MinSize() walk.Size {
	if l.region == kCardInset {
		// A card frame delegates its size to the inset content. Reporting it
		// here lets scroll views compute the real height of a page of cards.
		if children := l.Children(); len(children) > 0 {
			if child, ok := children[0].(walk.MinSizer); ok {
				size := child.MinSize()
				return walk.Size{Width: size.Width + 2, Height: size.Height + 2}
			}
		}
	}
	return walk.Size{}
}

func (l *kaskadLayoutItem) MinSizeForSize(size walk.Size) walk.Size { return l.MinSize() }
func (*kaskadLayoutItem) HasHeightForWidth() bool                   { return false }
func (*kaskadLayoutItem) HeightForWidth(int) int                    { return 0 }

func (l *kaskadLayoutItem) PerformLayout() []walk.LayoutResultItem {
	size := l.Geometry().ClientSize
	children := l.Children()
	px := func(dp int) int { return walk.IntFrom96DPI(dp, l.dpi) }
	result := make([]walk.LayoutResultItem, 0, len(children))
	add := func(i int, r walk.Rectangle) {
		if i < len(children) && children[i].Visible() {
			result = append(result, walk.LayoutResultItem{Item: children[i], Bounds: r})
		}
	}
	body := walk.Rectangle{Width: size.Width, Height: size.Height}
	switch l.region {
	case kShell: // Sidebar, then content.
		side := min(px(190), size.Width)
		add(0, walk.Rectangle{Width: side, Height: size.Height})
		add(1, walk.Rectangle{X: side, Width: size.Width - side, Height: size.Height})
	case kSidebar: // Scrollable navigation and account anchored at the bottom.
		footer := min(px(72), size.Height)
		add(0, walk.Rectangle{Width: size.Width, Height: max(0, size.Height-footer)})
		add(1, walk.Rectangle{Y: size.Height - footer, Width: size.Width, Height: footer})
	case kContent: // One visible page: dashboard, advanced, or hidden tabs.
		for i := range children {
			add(i, body)
		}
	case kDashboard: // Sign-in, home, applications, devices, then optional status.
		if len(children) > 4 && children[4].Visible() {
			footer := min(px(36), size.Height)
			body.Height -= footer
			add(4, walk.Rectangle{X: px(24), Y: body.Height, Width: max(0, body.Width-px(48)), Height: footer})
		}
		w := min(px(418), max(0, body.Width-px(24)))
		h := min(px(400), body.Height)
		add(0, walk.Rectangle{X: (body.Width - w) / 2, Y: (body.Height - h) / 2, Width: w, Height: h})
		add(1, body)
		add(2, body)
		add(3, body)
	case kCardInset:
		inset := max(px(1), 1)
		add(0, walk.Rectangle{X: inset, Y: inset, Width: max(0, size.Width-2*inset), Height: max(0, size.Height-2*inset)})
	case kHomeSummary:
		pad, width, height := px(12), px(151), px(58)
		right := size.Width - pad - width
		add(0, walk.Rectangle{X: pad, Width: max(0, right-pad-px(8)), Height: size.Height})
		add(1, walk.Rectangle{X: right, Y: (size.Height - height) / 2, Width: width, Height: height})
	case kHomeSummaryText:
		heights := [...]int{px(24), px(17), px(16), px(16)}
		y := (size.Height - heights[0] - heights[1] - heights[2] - heights[3]) / 2
		for i, height := range heights {
			add(i, walk.Rectangle{Y: y, Width: size.Width, Height: height})
			y += height
		}
	case kCabinetRouteRow:
		icon, toggle, right := px(20), px(50), size.Width-px(12)
		if len(children) > 3 {
			// Application rows also have a Remove button before the switch.
			remove := px(70)
			add(3, walk.Rectangle{X: right - toggle - px(8) - remove, Y: (size.Height - px(24)) / 2, Width: remove, Height: px(24)})
			right -= toggle + px(8) + remove + px(8)
		}
		left := px(44)
		add(0, walk.Rectangle{X: px(16), Y: (size.Height - icon) / 2, Width: icon, Height: icon})
		add(1, walk.Rectangle{X: left, Width: max(0, right-toggle-px(10)-left), Height: size.Height})
		add(2, walk.Rectangle{X: right - toggle, Y: (size.Height - px(24)) / 2, Width: toggle, Height: px(24)})
	case kCabinetRouteText:
		detail := min(px(192), size.Width*2/5)
		add(0, walk.Rectangle{Width: max(0, detail-px(8)), Height: size.Height})
		add(1, walk.Rectangle{X: detail, Width: size.Width - detail, Height: size.Height})
	case kAppRow: // Icon, text, then edit, switch and remove at the right.
		pad, icon := px(12), px(20)
		left := px(44)
		editW, toggleW, trashW, gap := px(28), px(50), px(28), px(8)
		trashX := size.Width - pad - trashW
		toggleX := trashX - gap - toggleW
		editX := toggleX - gap - editW
		add(0, walk.Rectangle{X: pad, Y: (size.Height - icon) / 2, Width: icon, Height: icon})
		add(1, walk.Rectangle{X: left, Width: max(0, editX-px(10)-left), Height: size.Height})
		for i, x := range []int{editX, toggleX, trashX} {
			width := editW
			if i == 1 {
				width = toggleW
			}
			add(2+i, walk.Rectangle{X: x, Y: (size.Height - px(24)) / 2, Width: width, Height: px(24)})
		}
	case kInputText:
		height := min(px(18), size.Height)
		add(0, walk.Rectangle{X: px(9), Y: (size.Height - height) / 2, Width: max(0, size.Width-px(18)), Height: height})
	case kAdvanced: // The chosen section fills the content area.
		for i := range children {
			add(i, body)
		}
	case kDevices: // Header, list, details and actions.
		pad := px(18)
		body := walk.Rectangle{X: pad, Width: max(0, size.Width-2*pad)}
		header := min(px(46), size.Height)
		add(0, walk.Rectangle{X: body.X, Width: body.Width, Height: header})
		actions := min(px(40), max(0, size.Height-header))
		remaining := max(0, size.Height-header-actions-2*px(8))
		details := min(px(118), remaining)
		// Keep the list at whole rows: its header, 58 px per device and a
		// small margin so the last row is never clipped by a few pixels.
		space := max(0, remaining-details)
		rows := min(5, max(3, (space-px(46))/max(1, px(58))))
		list := min(space, px(46)+rows*px(58))
		add(1, walk.Rectangle{X: body.X, Y: header, Width: body.Width, Height: list})
		add(2, walk.Rectangle{X: body.X, Y: header + list + px(8), Width: body.Width, Height: details})
		add(3, walk.Rectangle{X: body.X, Y: size.Height - actions, Width: body.Width, Height: actions})
	case kPageViewport: // One scrolled child; its height is its natural height.
		if len(children) > 0 && children[0].Visible() {
			height := size.Height
			if sizer, ok := children[0].(walk.MinSizer); ok {
				height = max(height, sizer.MinSize().Height)
			}
			offset := max(0, min(l.offset, height-size.Height))
			add(0, walk.Rectangle{Y: -offset, Width: size.Width, Height: height})
		}
	case kAdvancedTunnels: // Selected tunnel details, then persistent actions.
		side := px(24)
		body := walk.Rectangle{X: side, Y: px(20), Width: max(0, size.Width-2*side), Height: max(0, size.Height-px(20)-px(16))}
		actions := min(px(42), body.Height)
		add(0, walk.Rectangle{X: body.X, Y: body.Y, Width: body.Width, Height: max(0, body.Height-actions-px(8))})
		add(1, walk.Rectangle{X: body.X, Y: body.Y + max(0, body.Height-actions), Width: body.Width, Height: actions})
	}
	return result
}
