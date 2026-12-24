//go:build mygo

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"github.com/egoist/mygo"
)

func newTray(state *HomeViewState) (*mygo.Tray, error) {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "main",
		Icon:           trayIcon(),
		IconIsTemplate: false,
		ToolTip:        "LocalSend Go",
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开", Click: func(*mygo.MenuItem, *mygo.Window) { state.showWindow() }},
			mygo.Separator(),
			{Role: mygo.RoleQuit, Label: "退出"},
		}),
	})
	if err != nil {
		return nil, err
	}
	tray.OnClick(state.showWindow)
	return tray, nil
}

func trayIcon() []byte {
	var out bytes.Buffer
	_ = png.Encode(&out, appIcon())
	return out.Bytes()
}

// The tray and the window share the same mark, drawn at 4x and averaged
// down for antialiasing without depending on a packaged file.
func appIcon() *image.NRGBA {
	const (
		size   = 32
		scale  = 4
		canvas = size * scale
		unit   = canvas / 64
	)
	background := color.NRGBA{R: 0x08, G: 0x12, B: 0x1b, A: 0xff}
	border := color.NRGBA{R: 0x29, G: 0x47, B: 0x5a, A: 0xff}
	accent := color.NRGBA{R: 0x76, G: 0xdc, B: 0xff, A: 0xff}
	text := color.NRGBA{R: 0xe2, G: 0xf4, B: 0xff, A: 0xff}

	icon := image.NewNRGBA(image.Rect(0, 0, canvas, canvas))

	// Squircle: fill the outer shape with the border, then inset the surface.
	fillRoundedRect(icon, 1*unit, 1*unit, 63*unit, 63*unit, 14*unit, border)
	fillRoundedRect(icon, 3*unit, 3*unit, 61*unit, 61*unit, 12*unit, background)

	// Top arrow points right.
	fillRect(icon, 8*unit, 21*unit, 42*unit, 27*unit, accent)
	fillCircle(icon, 8*unit, 24*unit, 3*unit, accent)
	fillTriangle(icon, 48*unit, 24*unit, 40*unit, 16*unit, 40*unit, 32*unit, accent)

	// Bottom arrow points left.
	fillRect(icon, 22*unit, 37*unit, 56*unit, 43*unit, text)
	fillCircle(icon, 56*unit, 40*unit, 3*unit, text)
	fillTriangle(icon, 16*unit, 40*unit, 24*unit, 32*unit, 24*unit, 48*unit, text)

	return downsample(icon, size, scale)
}

func downsample(src *image.NRGBA, size, scale int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	area := uint32(scale * scale)
	for y := range size {
		for x := range size {
			var r, g, b, a uint32
			for dy := range scale {
				for dx := range scale {
					c := src.NRGBAAt(x*scale+dx, y*scale+dy)
					r += uint32(c.R)
					g += uint32(c.G)
					b += uint32(c.B)
					a += uint32(c.A)
				}
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r / area),
				G: uint8(g / area),
				B: uint8(b / area),
				A: uint8(a / area),
			})
		}
	}
	return dst
}

func fillRect(dst *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dst.SetNRGBA(x, y, c)
		}
	}
}

func fillCircle(dst *image.NRGBA, cx, cy, r int, c color.NRGBA) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				dst.SetNRGBA(x, y, c)
			}
		}
	}
}

func fillRoundedRect(dst *image.NRGBA, x0, y0, x1, y1, r int, c color.NRGBA) {
	if r < 0 {
		r = 0
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if insideRoundedRect(x, y, x0, y0, x1, y1, r) {
				dst.SetNRGBA(x, y, c)
			}
		}
	}
}

func insideRoundedRect(x, y, x0, y0, x1, y1, r int) bool {
	if x < x0 || x >= x1 || y < y0 || y >= y1 {
		return false
	}
	if r == 0 {
		return true
	}
	insideCorner := func(cx, cy int) bool {
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= r*r
	}
	switch {
	case x < x0+r && y < y0+r:
		return insideCorner(x0+r, y0+r)
	case x >= x1-r && y < y0+r:
		return insideCorner(x1-r-1, y0+r)
	case x < x0+r && y >= y1-r:
		return insideCorner(x0+r, y1-r-1)
	case x >= x1-r && y >= y1-r:
		return insideCorner(x1-r-1, y1-r-1)
	default:
		return true
	}
}

func fillTriangle(dst *image.NRGBA, ax, ay, bx, by, cx, cy int, c color.NRGBA) {
	minX := min(ax, bx, cx)
	maxX := max(ax, bx, cx)
	minY := min(ay, by, cy)
	maxY := max(ay, by, cy)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d1 := edge(ax, ay, bx, by, x, y)
			d2 := edge(bx, by, cx, cy, x, y)
			d3 := edge(cx, cy, ax, ay, x, y)
			hasNegative := d1 < 0 || d2 < 0 || d3 < 0
			hasPositive := d1 > 0 || d2 > 0 || d3 > 0
			if !(hasNegative && hasPositive) {
				dst.SetNRGBA(x, y, c)
			}
		}
	}
}

func edge(ax, ay, bx, by, px, py int) int {
	return (px-ax)*(by-ay) - (py-ay)*(bx-ax)
}
