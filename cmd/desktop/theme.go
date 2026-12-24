//go:build mygo

package main

import "github.com/egoist/mygo/ui"

// Hairline is the only border width the desktop UI draws. One device pixel at
// 1x reads as a line; anything thicker reads as a box.
const hairline float32 = 0.5

// The type scale: three sizes, no more. Title names a panel or a page state,
// body is content and controls, meta is everything the user reads second.
// When the hierarchy needs more, use weight and text color, not size.
const (
	typeTitle float32 = 15
	typeBody  float32 = 13
	typeMeta  float32 = 12
)

// Corner radii for a panel, a nested card, a control and a circle.
const (
	radiusPanel   float32 = 16
	radiusCard    float32 = 10
	radiusControl float32 = 8
	radiusPill    float32 = 999
)

const (
	panelGap       float32 = 16
	panelPad       float32 = 20
	cardPad        float32 = 13
	cardGap        float32 = 8
	panelHeaderGap float32 = 12
	listGap        float32 = 9
	rowPadV        float32 = 11
	rowPadH        float32 = 8
	topBarH        float32 = 40
	statusLineH    float32 = 22
	pagePad        float32 = 22
	devicesWidth   float32 = 336
	workbenchGrow  float32 = 64
	devicesGrow    float32 = 36

	dialogWidth   float32 = 500
	settingsWidth float32 = 560
	pageGap       float32 = 16
	avatarSize    float32 = 34
	iconButton    float32 = 36
	removeButton  float32 = 28
	pickButtonW   float32 = 150
	pickButtonH   float32 = 40
	sendButtonW   float32 = 228
	sendButtonH   float32 = 40
	offerListMaxH float32 = 170
	percentLimit  float32 = 92
)

// Let Mica show between panels. Cards and dialogs need solid backgrounds
// so their contents stay readable over both window materials and other UI.
func desktopTheme(dark bool, prefs ui.Preferences) *ui.Theme {
	var t *ui.Theme
	if dark {
		t = ui.DarkTheme()
		t.Background = ui.Hex("#0d151f")
		t.Surface = ui.Hex("#15212e")
		t.SurfaceHover = ui.Hex("#1c2c3c")
		t.SurfacePressed = ui.Hex("#263b4d")
		t.Border = ui.Hex("#385064")
		t.Text = ui.Hex("#ecf6ff")
		t.TextMuted = ui.Hex("#a4bbcc")
		t.Danger = ui.Hex("#ff99a8")
		t.Warning = ui.Hex("#ffd18a")
		t.Success = ui.Hex("#77e6ae")
		t.Scrollbar = ui.Hex("#567287")
		if prefs.Accent.A == 0 {
			prefs.Accent = ui.Hex("#76dcff")
		}
	} else {
		t = ui.LightTheme()
		t.Background = ui.Hex("#edf2f8")
		t.Surface = ui.Hex("#fcfdff")
		t.SurfaceHover = ui.Hex("#f1f5fa")
		t.SurfacePressed = ui.Hex("#e1eaf4")
		t.Border = ui.Hex("#c3d0df")
		t.Text = ui.Hex("#17283b")
		t.TextMuted = ui.Hex("#50647a")
		t.Danger = ui.Hex("#b3233b")
		t.Warning = ui.Hex("#895000")
		t.Success = ui.Hex("#126847")
		t.Scrollbar = ui.Hex("#91a6bd")
		if prefs.Accent.A == 0 {
			prefs.Accent = ui.Hex("#0067b8")
		}
	}
	if !prefs.ReduceTransparency && !prefs.HighContrast {
		t.Background = ui.Transparent
	}
	t.Radius = radiusControl
	t.Spacing = 4
	t.FontSize = typeBody
	return t.WithPreferences(prefs)
}

func dialogScrim(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.RGBA(2, 7, 12, 0.60)
	}
	return ui.RGBA(16, 30, 50, 0.30)
}

// panel starts a page-level surface: background, hairline, panel radius.
func panel(c *ui.Context) ui.Element {
	t := c.Theme()
	return ui.Column(c).Padding(panelPad).Gap(pageGap).Radius(radiusPanel).
		Background(t.Surface).Border(hairline, t.Border)
}

// card starts a row-level surface inside a panel.
func card(c *ui.Context) ui.Element {
	t := c.Theme()
	return ui.Column(c).FillWidth().Padding(cardPad).Gap(cardGap).Radius(radiusCard).
		Background(t.SurfaceHover).Border(hairline, t.Border)
}

// meta renders secondary text.
func meta(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(typeMeta).TextColor(c.Theme().TextMuted)
}

// metaTextf is the formatted form of meta.
func metaTextf(c *ui.Context, format string, args ...any) ui.Element {
	return ui.Textf(c, format, args...).FontSize(typeMeta).TextColor(c.Theme().TextMuted)
}

// quietButton is a secondary action.
func quietButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return ui.Button(c, label).Padding(6, 10).Radius(radiusControl).
		Background(t.Surface).Border(hairline, t.Border).TextColor(t.Text)
}

// bareButton is a small icon button with no fill of its own.
func bareButton(c *ui.Context, label string, size float32) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c).Width(size).Height(size).Radius(radiusControl).TextColor(t.TextMuted)
	if button.Pressed() {
		button.Background(t.SurfacePressed)
	} else if button.Hovered() {
		button.Background(t.SurfaceHover).TextColor(t.Text)
	}
	return button.Children(func() { ui.Text(c, label) })
}
