package ui

import (
	"image"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// The pencil and trash can occupy adjacent 20×20 cells.
const appActionSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 20">
  <g fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
    <path d="M3 17l1-4.4L13.6 3a1.7 1.7 0 0 1 2.4 0l1 1a1.7 1.7 0 0 1 0 2.4L7.4 16 3 17z M12 4.6l3.4 3.4"/>
    <path d="M22.8 5.7h14.4 M27.5 5.7V3.9a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1v1.8
             M24.5 5.7l.8 9.6a2 2 0 0 0 2 1.8h5.4a2 2 0 0 0 2-1.8l.8-9.6
             M28.3 8.7v5.4 M31.7 8.7v5.4"/>
  </g>
</svg>`

func appActionImage(size int, foreground string) (*image.RGBA, error) {
	icon, err := oksvg.ReadReplacingCurrentColor(strings.NewReader(appActionSVG), foreground)
	if err != nil {
		return nil, err
	}
	width := 2 * size
	icon.SetTarget(0, 0, float64(width), float64(size))
	img := image.NewRGBA(image.Rect(0, 0, width, size))
	scanner := rasterx.NewScannerGV(width, size, img, img.Bounds())
	icon.Draw(rasterx.NewDasher(width, size, scanner), 1)
	return img, nil
}
