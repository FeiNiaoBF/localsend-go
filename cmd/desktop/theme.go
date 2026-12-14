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

// Corner radii, one per layer: a panel, a card inside it, a control inside
// that, a pill, and a round dot sized from pillDot.
const (
	radiusPanel   float32 = 16
	radiusCard    float32 = 10
	radiusControl float32 = 8
	radiusPill    float32 = 999
)

// layout holds the fixed sizes the page geometry depends on.
const (
	panelGap       float32 = 18
	panelPad       float32 = 20
	cardPad        float32 = 13
	cardGap        float32 = 8
	panelHeaderGap float32 = 12
	listGap        float32 = 9
	rowPadV        float32 = 10
	rowPadH        float32 = 12
	topBarH        float32 = 48
	statusLineH    float32 = 22
	pagePad        float32 = 22
	workbenchGrow  float32 = 64
	devicesGrow    float32 = 36

	dialogWidth   float32 = 500
	settingsWidth float32 = 560
	pageGap       float32 = 14
	pillDot       float32 = 8
	avatarSize    float32 = 28
	iconButton    float32 = 36
	removeButton  float32 = 28
	pickButtonW   float32 = 220
	pickButtonH   float32 = 54
	sendButtonH   float32 = 40
	offerListMaxH float32 = 170
	percentLimit  float32 = 92
)

// desktopTheme returns the one theme the app uses. Every color in the UI comes
// from here; a widget never picks its own.
//
// The page background is translucent rather than black: the window carries a
// system material (Mica on Windows 11, the under-window vibrancy elsewhere), and
// painting an opaque color over it would hide the only part of the design that
// makes the app look native. The panels sit on that material as solid surfaces,
// so text keeps a known backdrop.
func desktopTheme(accent ui.Color, opaque bool) *ui.Theme {
	t := ui.DarkTheme()
	page := ui.Transparent
	if opaque {
		// The desktop asked for opaque surfaces, so the material is not drawn
		// and the page has to carry the background itself.
		page = ui.Hex("#08121b")
	}
	t.Background = page
	t.Surface = ui.Hex("#0f1d29").Alpha(0.86)
	t.SurfaceHover = ui.Hex("#142737").Alpha(0.92)
	t.SurfacePressed = ui.Hex("#183044")
	t.Border = ui.Hex("#29475a")
	t.Text = ui.Hex("#e2f4ff")
	t.TextMuted = ui.Hex("#83a2b4")
	t.Accent = accent
	t.AccentHover = accent.Mix(ui.RGB(255, 255, 255), 0.16)
	t.AccentPressed = accent.Mix(ui.RGB(0, 0, 0), 0.12)
	t.AccentText = ui.Hex("#06131b")
	t.Inverse = ui.Hex("#0f1d29")
	t.InverseText = ui.Hex("#e2f4ff")
	t.Danger = ui.Hex("#ff8296")
	t.Warning = ui.Hex("#ffd18a")
	t.Success = ui.Hex("#77e6ae")
	t.Selection = t.Accent.Alpha(0.28)
	t.Focus = t.Accent
	t.Scrollbar = ui.Hex("#345a70")
	t.Radius = radiusControl
	t.Spacing = 4
	t.FontSize = typeBody
	return t
}

// defaultAccent is the cyan the page carried before it followed the desktop.
// It stays as the fallback for a desktop that reports no accent color.
var defaultAccent = ui.Hex("#76dcff")

// systemAccent reads the desktop's accent color, so a user who picks a color in
// Windows settings sees the app follow it. A desktop without one, or one asking
// for less transparency, gets the fallback and opaque panels instead.
func systemAccent(c *ui.Context) (accent ui.Color, opaque bool) {
	prefs := c.Preferences()
	if prefs.Accent.A == 0 {
		return defaultAccent, prefs.ReduceTransparency
	}
	return ui.RGB(prefs.Accent.R, prefs.Accent.G, prefs.Accent.B), prefs.ReduceTransparency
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

// quietButton is the secondary action: send, cancel, reset, clear.
func quietButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return ui.Button(c, label).Padding(6, 10).Radius(radiusControl).
		Background(t.Surface).Border(hairline, t.Border).TextColor(t.TextMuted)
}

// bareButton is a small icon button with no fill of its own.
func bareButton(c *ui.Context, label string, size float32) ui.Element {
	t := c.Theme()
	return ui.Button(c, label).Width(size).Height(size).Padding(0).
		Background(t.Surface).Border(hairline, t.Border).TextColor(t.TextMuted)
}
