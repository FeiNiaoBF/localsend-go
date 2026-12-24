//go:build mygo

// Command desktop is the MyGo native desktop MVP for LocalSend Go.
//
// Run with:
//
//	go run -tags mygo ./cmd/desktop
package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const appName = "localsend-go"

// A plain go build can supply -X main.version=vX.Y.Z. MyGo packages
// already carry their version through mygo build -version.
var version string

func desktopVersion(injected, packaged string) string {
	if injected != "" {
		return injected
	}
	if packaged == "" {
		return "dev"
	}
	return "v" + strings.TrimPrefix(packaged, "v")
}

func main() {
	logPath, closeLog := setupLogging()
	defer closeLog()

	state, err := newHomeState()
	if err != nil {
		slog.Error("start desktop", "error", err, "log", logPath)
		closeLog()
		os.Exit(1)
	}

	var quitting bool
	var tray *mygo.Tray
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting = true
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		state.stop()
		if tray != nil {
			tray.Destroy()
		}
	})
	mygo.App.WhenReady(func() {
		state.mu.Lock()
		state.win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "LocalSend Go",
			Width:  1180,
			Height: 760,
			// The device column needs room for a name, an address and a
			// full-width send button; below this the two panels stop fitting.
			MinWidth:  1020,
			MinHeight: 640,
			// The page paints no background of its own, so the window's material
			// is what shows through it: Mica on Windows 11, the under-window
			// vibrancy on macOS, and nothing on a desktop with no material, where
			// the theme's background is opaque instead.
			Transparent:     true,
			Vibrancy:        mygo.VibrancyMica,
			BackgroundColor: "light-dark(#eef1f6, #0a1119)",
			Content:         ui.View(state.view),
		})
		win := state.win
		state.mu.Unlock()

		tray, err = newTray(state)
		if err != nil {
			slog.Error("create tray", "error", err)
		}
		win.OnClose(func(e *mygo.CloseEvent) {
			if quitting || tray == nil {
				return
			}
			e.PreventDefault()
			win.Hide()
		})
		win.Invalidate()
	})
	if err := mygo.App.Run(); err != nil {
		slog.Error("MyGo exited", "error", err, "log", logPath)
		closeLog()
		os.Exit(1)
	}
}

// setupLogging writes desktop logs to MyGo's per-app log directory. GUI
// executables have no usable standard error, so a failed startup must leave
// its error in a known file.
func setupLogging() (path string, close func()) {
	mygo.App.SetName(appName)
	dir, err := mygo.App.Path(mygo.PathLogs)
	if err != nil {
		return "", func() {}
	}
	path = filepath.Join(dir, "desktop.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return path, func() {}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(file, nil)))
	return path, func() { _ = file.Close() }
}
