// Package windowstate decides where the Wails window opens and remembers its
// geometry between runs.
//
// The placement rules are plain arithmetic so they build and test on every
// platform, including the Linux build machine. Reading and writing the
// remembered rectangle lives in store_windows.go and only compiles on Windows.
package windowstate

// Rect is a window or monitor rectangle in device-independent pixels, the same
// unit the Wails window options use.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Limits describe the size bounds the window should honour. The minimum sizes
// match the WebView host; the default size is used when nothing is remembered.
type Limits struct {
	MinWidth      int
	MinHeight     int
	DefaultWidth  int
	DefaultHeight int
}

// Placement is the rectangle the window should open with. Centered asks the
// window manager to centre the window on its screen instead of using X and Y.
type Placement struct {
	Rect
	Centered bool
}

// Fit turns a remembered rectangle into a safe start position.
//
// The first work area is treated as the primary screen. The saved rectangle is
// matched to the screen it overlaps most; when it lies entirely outside every
// screen (a monitor was unplugged, for example) the primary screen is used.
// The result always lies completely inside the chosen work area, so the title
// bar cannot end up above the desktop or outside the panel area on small
// screens such as 1024x768.
//
// A nil or degenerate saved rectangle produces the default size, centred.
func Fit(saved *Rect, workAreas []Rect, limits Limits) Placement {
	defaultWidth := maxInt(limits.DefaultWidth, limits.MinWidth)
	defaultHeight := maxInt(limits.DefaultHeight, limits.MinHeight)
	defaults := Rect{Width: defaultWidth, Height: defaultHeight}

	if len(workAreas) == 0 {
		// No screen information: keep the remembered size but never produce an
		// empty window.
		if !usable(saved) {
			return Placement{Rect: defaults, Centered: true}
		}
		return Placement{Rect: Rect{
			X:      saved.X,
			Y:      saved.Y,
			Width:  maxInt(saved.Width, maxInt(limits.MinWidth, 1)),
			Height: maxInt(saved.Height, maxInt(limits.MinHeight, 1)),
		}}
	}

	area := bestArea(saved, workAreas)

	if !usable(saved) {
		return Placement{Rect: Rect{
			X:      area.X,
			Y:      area.Y,
			Width:  boundedSize(defaultWidth, limits.MinWidth, area.Width),
			Height: boundedSize(defaultHeight, limits.MinHeight, area.Height),
		}, Centered: true}
	}

	width := boundedSize(saved.Width, limits.MinWidth, area.Width)
	height := boundedSize(saved.Height, limits.MinHeight, area.Height)
	return Placement{Rect: Rect{
		X:      clamp(saved.X, area.X, area.X+area.Width-width),
		Y:      clamp(saved.Y, area.Y, area.Y+area.Height-height),
		Width:  width,
		Height: height,
	}}
}

// usable reports whether a saved rectangle describes a real window.
func usable(rect *Rect) bool {
	return rect != nil && rect.Width > 0 && rect.Height > 0
}

// bestArea returns the work area that covers the largest part of the saved
// rectangle, falling back to the first (primary) area.
func bestArea(saved *Rect, workAreas []Rect) Rect {
	best := workAreas[0]
	if saved == nil {
		return best
	}
	bestOverlap := overlap(*saved, best)
	for _, area := range workAreas[1:] {
		if candidate := overlap(*saved, area); candidate > bestOverlap {
			best, bestOverlap = area, candidate
		}
	}
	return best
}

// overlap returns the area of the intersection of two rectangles, or zero when
// they do not intersect.
func overlap(a, b Rect) int {
	left := maxInt(a.X, b.X)
	top := maxInt(a.Y, b.Y)
	right := minInt(a.X+a.Width, b.X+b.Width)
	bottom := minInt(a.Y+a.Height, b.Y+b.Height)
	if right <= left || bottom <= top {
		return 0
	}
	return (right - left) * (bottom - top)
}

// boundedSize applies a minimum and a maximum that may be smaller than the
// minimum, which happens on screens narrower than the window's minimum size.
func boundedSize(value, minimum, available int) int {
	if available <= 0 {
		return maxInt(value, 1)
	}
	value = maxInt(value, minimum)
	value = minInt(value, available)
	return maxInt(value, 1)
}

// clamp limits value to [low, high], tolerating an inverted range.
func clamp(value, low, high int) int {
	if high < low {
		high = low
	}
	return minInt(maxInt(value, low), high)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
