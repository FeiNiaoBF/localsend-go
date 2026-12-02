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
		IconIsTemplate: true,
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

// trayIcon draws a simple 32x32 template icon so the tray never depends on a
// packaged image file.
func trayIcon() []byte {
	const size = 32
	icon := image.NewNRGBA(image.Rect(0, 0, size, size))
	ink := color.NRGBA{A: 0xff}
	for y := range size {
		for x := range size {
			dx, dy := x-size/2, y-size/2
			if dx*dx+dy*dy <= 13*13 {
				icon.SetNRGBA(x, y, ink)
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, icon)
	return out.Bytes()
}
