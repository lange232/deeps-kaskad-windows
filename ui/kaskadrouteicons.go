package ui

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// routeIcons are the icons a user can pick for a self-defined route group.
// The identifiers are stored in the profile settings.
var routeIcons = []struct {
	ID string
	EN string
	RU string
}{
	{"globe", "Globe", "Глобус"},
	{"shield", "Shield", "Щит"},
	{"cloud", "Cloud", "Облако"},
	{"chat", "Chat", "Чат"},
	{"lock", "Lock", "Замок"},
	{"route", "Route", "Маршрут"},
}

var (
	kShell32       = windows.NewLazySystemDLL("shell32.dll")
	kExtractIconEx = kShell32.NewProc("ExtractIconExW")
	kDrawIconEx    = kUser32.NewProc("DrawIconEx")
	kDestroyIcon   = kUser32.NewProc("DestroyIcon")
)

// routeExeIcons caches icons extracted from executables; the number of
// distinct paths a user picks is small.
var routeExeIcons = make(map[string]win.HICON)

func presetRouteIcon(id, path string) string {
	if path != "" {
		return path
	}
	switch id {
	case "telegram":
		return "chat"
	case "cloudflare":
		return "cloud"
	default:
		return "route"
	}
}

func routeExeIcon(path string, size int) win.HICON {
	if path == "" {
		return 0
	}
	key := path + "|" + strconv.Itoa(size)
	if icon, ok := routeExeIcons[key]; ok {
		return icon
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var large, small win.HICON
	count, _, _ := kExtractIconEx.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if count == 0 {
		return 0
	}
	chosen, unused := large, small
	if size <= 16 {
		chosen, unused = small, large
	}
	if unused != 0 {
		kDestroyIcon.Call(uintptr(unused))
	}
	routeExeIcons[key] = chosen
	return chosen
}

// routeIconImage returns a bitmap for a stored route icon: an executable icon
// for "exe:<path>" or one of the built-in glyphs.
func routeIconImage(icon string, size int) (walk.Image, bool) {
	if strings.HasSuffix(strings.ToLower(icon), ".png") {
		if bitmap, err := walk.NewBitmapFromFile(icon); err == nil {
			return bitmap, true
		}
		return nil, false
	}
	if path, ok := strings.CutPrefix(icon, "exe:"); ok {
		extracted, err := walk.NewIconExtractedFromFileWithSize(path, 0, size)
		if err != nil {
			return nil, false
		}
		bitmap, err := walk.NewBitmapFromIcon(extracted, walk.Size{Width: size, Height: size})
		extracted.Dispose()
		if err != nil {
			return nil, false
		}
		return bitmap, true
	}
	bitmap, err := walk.NewBitmapFromImage(routeGlyphImage(icon, size))
	if err != nil {
		return nil, false
	}
	return bitmap, true
}

// drawRouteIcon draws an executable icon or a built-in glyph into an HDC.
func drawRouteIcon(dc win.HDC, icon string, x, y, size int32) {
	if path, ok := strings.CutPrefix(icon, "exe:"); ok {
		if hicon := routeExeIcon(path, int(size)); hicon != 0 {
			kDrawIconEx.Call(uintptr(dc), uintptr(x), uintptr(y), uintptr(hicon),
				uintptr(size), uintptr(size), 0, 0, 3 /* DI_NORMAL */)
			return
		}
	}
	kRouteGlyph(dc, icon, x+size/2, y+size/2, size/2-1, kAccent)
}

// routeGlyphImage rasterises a built-in glyph for widgets that need an image.
func routeGlyphImage(id string, size int) image.Image {
	const scale = 4
	side := size * scale
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	accent := color.RGBA{R: 0x83, G: 0xb2, B: 0xfa, A: 0xff}
	cx, cy := float64(side)/2, float64(side)/2
	radius := float64(side)/2 - float64(scale)*1.5
	stroke := float64(scale) * 1.6
	set := func(x, y int) {
		if x >= 0 && y >= 0 && x < side && y < side {
			img.SetRGBA(x, y, accent)
		}
	}
	line := func(x1, y1, x2, y2 float64) {
		dx, dy := x2-x1, y2-y1
		length := math.Hypot(dx, dy)
		if length == 0 {
			return
		}
		steps := int(length * 2)
		for i := 0; i <= steps; i++ {
			t := float64(i) / float64(steps)
			px, py := x1+dx*t, y1+dy*t
			for oy := -int(stroke); oy <= int(stroke); oy++ {
				for ox := -int(stroke); ox <= int(stroke); ox++ {
					if math.Hypot(float64(ox), float64(oy)) <= stroke/2 {
						set(int(px)+ox, int(py)+oy)
					}
				}
			}
		}
	}
	ring := func(rx, ry float64) {
		for y := 0; y < side; y++ {
			for x := 0; x < side; x++ {
				dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
				if d := math.Hypot(dx, dy); math.Abs(d-1)*math.Min(rx, ry) <= stroke/2 {
					set(x, y)
				}
			}
		}
	}
	dot := func(x, y, r float64) {
		for oy := -int(r) - 1; oy <= int(r)+1; oy++ {
			for ox := -int(r) - 1; ox <= int(r)+1; ox++ {
				if math.Hypot(float64(ox), float64(oy)) <= r {
					set(int(x)+ox, int(y)+oy)
				}
			}
		}
	}
	switch id {
	case "shield":
		line(cx-radius, cy-radius, cx+radius, cy-radius)
		line(cx+radius, cy-radius, cx+radius, cy)
		line(cx+radius, cy, cx, cy+radius)
		line(cx, cy+radius, cx-radius, cy)
		line(cx-radius, cy, cx-radius, cy-radius)
	case "cloud":
		ring(radius*0.45, radius*0.35)
		ring(radius*0.40, radius*0.40)
		line(cx-radius, cy+radius*0.6, cx+radius, cy+radius*0.6)
	case "chat":
		line(cx-radius, cy-radius, cx+radius, cy-radius)
		line(cx+radius, cy-radius, cx+radius, cy+radius*0.4)
		line(cx+radius, cy+radius*0.4, cx-radius, cy+radius*0.4)
		line(cx-radius, cy+radius*0.4, cx-radius, cy-radius)
		line(cx-radius*0.2, cy+radius*0.4, cx-radius*0.2, cy+radius)
	case "lock":
		line(cx-radius*0.7, cy-radius*0.1, cx+radius*0.7, cy-radius*0.1)
		line(cx+radius*0.7, cy-radius*0.1, cx+radius*0.7, cy+radius)
		line(cx+radius*0.7, cy+radius, cx-radius*0.7, cy+radius)
		line(cx-radius*0.7, cy+radius, cx-radius*0.7, cy-radius*0.1)
		ring(radius*0.45, radius*0.45)
	case "route":
		line(cx-radius, cy+radius*0.6, cx-radius*0.1, cy-radius*0.4)
		line(cx-radius*0.1, cy-radius*0.4, cx+radius*0.7, cy+radius*0.2)
		dot(cx-radius, cy+radius*0.6, stroke*0.8)
		dot(cx+radius*0.7, cy+radius*0.2, stroke*0.8)
	case "pencil":
		line(cx-radius*0.7, cy+radius*0.8, cx+radius*0.45, cy-radius*0.45)
		line(cx+radius*0.45, cy-radius*0.45, cx+radius*0.8, cy-radius*0.1)
		line(cx+radius*0.8, cy-radius*0.1, cx-radius*0.35, cy+radius)
		line(cx-radius*0.35, cy+radius, cx-radius*0.7, cy+radius*0.8)
	case "app":
		line(cx-radius, cy-radius, cx+radius, cy-radius)
		line(cx+radius, cy-radius, cx+radius, cy+radius)
		line(cx+radius, cy+radius, cx-radius, cy+radius)
		line(cx-radius, cy+radius, cx-radius, cy-radius)
		line(cx-radius, cy-radius*0.2, cx+radius, cy-radius*0.2)
	case "trash":
		line(cx-radius, cy-radius*0.55, cx+radius, cy-radius*0.55)
		line(cx-radius*0.45, cy-radius*0.55, cx-radius*0.45, cy-radius*0.9)
		line(cx-radius*0.45, cy-radius*0.9, cx+radius*0.45, cy-radius*0.9)
		line(cx+radius*0.45, cy-radius*0.9, cx+radius*0.45, cy-radius*0.55)
		line(cx-radius*0.6, cy-radius*0.55, cx-radius*0.42, cy+radius)
		line(cx-radius*0.42, cy+radius, cx+radius*0.42, cy+radius)
		line(cx+radius*0.42, cy+radius, cx+radius*0.6, cy-radius*0.55)
		line(0, cy-radius*0.35, 0, cy+radius*0.65)
	default: // globe
		ring(radius, radius)
		ring(radius*0.5, radius)
		line(cx-radius, cy, cx+radius, cy)
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a uint32
			for sy := 0; sy < scale; sy++ {
				for sx := 0; sx < scale; sx++ {
					pr, pg, pb, pa := img.At(x*scale+sx, y*scale+sy).RGBA()
					r += pr
					g += pg
					b += pb
					a += pa
				}
			}
			n := uint32(scale * scale)
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(r / n >> 8), G: uint8(g / n >> 8), B: uint8(b / n >> 8), A: uint8(a / n >> 8),
			})
		}
	}
	return out
}

// kRouteGlyph draws one icon with GDI lines and ellipses, like the other
// settings glyphs, so no image assets are needed.
func kRouteGlyph(dc win.HDC, icon string, cx, cy, r int32, color walk.Color) {
	pen, _, _ := kCreatePen.Call(0, uintptr(max(1, r/7)), uintptr(color))
	oldPen := win.SelectObject(dc, win.HGDIOBJ(pen))
	oldBrush := win.SelectObject(dc, win.GetStockObject(win.HOLLOW_BRUSH))
	defer func() {
		win.SelectObject(dc, oldBrush)
		win.SelectObject(dc, oldPen)
		win.DeleteObject(win.HGDIOBJ(pen))
	}()
	line := func(x1, y1, x2, y2 int32) {
		win.MoveToEx(dc, int(cx+x1), int(cy+y1), nil)
		win.LineTo(dc, cx+x2, cy+y2)
	}
	arc := func(radiusX, radiusY, from, to int32, steps int) {
		for i := 0; i <= steps; i++ {
			angle := float64(from+(to-from)*int32(i)/int32(steps)) * math.Pi / 180
			x := cx + int32(float64(radiusX)*math.Cos(angle))
			y := cy + int32(float64(radiusY)*math.Sin(angle))
			if i == 0 {
				win.MoveToEx(dc, int(x), int(y), nil)
				continue
			}
			win.LineTo(dc, x, y)
		}
	}
	switch icon {
	case "shield":
		line(-r, -r, r, -r)
		line(r, -r, r, 0)
		line(r, 0, 0, r)
		line(0, r, -r, 0)
		line(-r, 0, -r, -r)
	case "cloud":
		win.Ellipse(dc, cx-r, cy-r/4, cx, cy+r)
		win.Ellipse(dc, cx-r/2, cy-r, cx+r/2, cy+r/2)
		win.Ellipse(dc, cx, cy-r/3, cx+r, cy+r*3/4)
		line(-r, r*3/4, r, r*3/4)
	case "chat":
		win.Rectangle_(dc, cx-r, cy-r, cx+r, cy+r/2)
		line(-r/2, cy+r/2, -r/2, cy+r)
		line(-r/2, cy+r, 0, cy+r/2)
	case "lock":
		win.Rectangle_(dc, cx-r*3/4, cy-r/6, cx+r*3/4, cy+r)
		arc(r*3/5, r*3/5, 180, 360, 12)
	case "route":
		line(-r, r, -r/4, -r/3)
		line(-r/4, -r/3, r*3/4, r/3)
		win.Ellipse(dc, cx-r-2, cy+r-2, cx-r+2, cy+r+2)
		win.Ellipse(dc, cx-r/4-2, cy-r/3-2, cx-r/4+2, cy-r/3+2)
		win.Ellipse(dc, cx+r*3/4-2, cy+r/3-2, cx+r*3/4+2, cy+r/3+2)
	case "pencil":
		line(-r*7/10, r*8/10, r*45/100, -r*45/100)
		line(r*45/100, -r*45/100, r*8/10, -r/10)
		line(r*8/10, -r/10, -r*35/100, r)
		line(-r*35/100, r, -r*7/10, r*8/10)
	case "app":
		win.Rectangle_(dc, cx-r, cy-r, cx+r, cy+r)
		line(-r, -r*2/10, r, -r*2/10)
	case "trash":
		line(-r, -r*55/100, r, -r*55/100)
		line(-r*45/100, -r*55/100, -r*45/100, -r*9/10)
		line(-r*45/100, -r*9/10, r*45/100, -r*9/10)
		line(r*45/100, -r*9/10, r*45/100, -r*55/100)
		line(-r*6/10, -r*55/100, -r*42/100, r)
		line(-r*42/100, r, r*42/100, r)
		line(r*42/100, r, r*6/10, -r*55/100)
		line(0, -r*35/100, 0, r*65/100)
	default: // globe
		win.Ellipse(dc, cx-r, cy-r, cx+r, cy+r)
		win.Ellipse(dc, cx-r/2, cy-r, cx+r/2, cy+r)
		line(-r, 0, r, 0)
	}
}
