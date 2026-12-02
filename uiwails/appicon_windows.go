//go:build windows

package uiwails

import (
	"bytes"
	"image"
	"image/png"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32            = windows.NewLazySystemDLL("shell32.dll")
	extractIconEx      = shell32.NewProc("ExtractIconExW")
	gdi32              = windows.NewLazySystemDLL("gdi32.dll")
	user32Icon         = windows.NewLazySystemDLL("user32.dll")
	createCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	deleteDC           = gdi32.NewProc("DeleteDC")
	createDIBSection   = gdi32.NewProc("CreateDIBSection")
	selectObjectIcon   = gdi32.NewProc("SelectObject")
	deleteObjectIcon   = gdi32.NewProc("DeleteObject")
	drawIconEx         = user32Icon.NewProc("DrawIconEx")
	destroyIcon        = user32Icon.NewProc("DestroyIcon")
	iconCache          = make(map[string][]byte)
	iconCacheMu        sync.Mutex
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

const dibRGBColors = 0

// appIconPNG renders an executable's icon to PNG at the requested size. The
// result is cached; a missing icon yields nil so the frontend can fall back to
// a generic box.
func appIconPNG(path string, size int32) []byte {
	if path == "" || size < 8 || size > 256 {
		return nil
	}
	key := path + "|" + itoa(int(size))
	iconCacheMu.Lock()
	if data, ok := iconCache[key]; ok {
		iconCacheMu.Unlock()
		return data
	}
	iconCacheMu.Unlock()

	data := renderIcon(path, size)
	iconCacheMu.Lock()
	iconCache[key] = data
	iconCacheMu.Unlock()
	return data
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits [8]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[i:])
}

func renderIcon(path string, size int32) []byte {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	var large, small uintptr
	count, _, _ := extractIconEx.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if count == 0 {
		return nil
	}
	// ExtractIconEx fills both handles; both must be released.
	if large != 0 {
		defer destroyIcon.Call(large)
	}
	if small != 0 && small != large {
		defer destroyIcon.Call(small)
	}
	icon := large
	if icon == 0 {
		icon = small
	}
	if icon == 0 {
		return nil
	}

	dc, _, _ := createCompatibleDC.Call(0)
	if dc == 0 {
		return nil
	}
	defer deleteDC.Call(dc)

	header := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       size,
		Height:      -size,
		Planes:      1,
		BitCount:    32,
		Compression: 0,
	}
	var bits unsafe.Pointer
	dib, _, _ := createDIBSection.Call(dc, uintptr(unsafe.Pointer(&header)), dibRGBColors,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil
	}
	defer deleteObjectIcon.Call(dib)

	previous, _, _ := selectObjectIcon.Call(dc, dib)
	defer selectObjectIcon.Call(dc, previous)

	raw := unsafe.Slice((*byte)(bits), int(size)*int(size)*4)
	for i := range raw {
		raw[i] = 0
	}
	drawIconEx.Call(dc, 0, 0, icon, uintptr(size), uintptr(size), 0, 0, 3)

	img := image.NewRGBA(image.Rect(0, 0, int(size), int(size)))
	opaque := false
	for i := 0; i < len(raw); i += 4 {
		b, g, r, a := raw[i], raw[i+1], raw[i+2], raw[i+3]
		img.Pix[i] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = a
		if a != 0 {
			opaque = true
		}
	}
	if !opaque {
		// Some icons are drawn without an alpha channel; keep their colours.
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 0xff
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return nil
	}
	return buffer.Bytes()
}
