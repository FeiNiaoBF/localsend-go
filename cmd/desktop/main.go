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

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	state, err := newHomeState()
	if err != nil {
		slog.Error("start desktop", "error", err)
		os.Exit(1)
	}
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		state.stop()
	})
	mygo.App.WhenReady(func() {
		state.mu.Lock()
		state.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "LocalSend Go",
			Width:     1180,
			Height:    760,
			MinWidth:  900,
			MinHeight: 600,
			Content:   ui.View(state.view),
		})
		win := state.win
		state.mu.Unlock()
		win.Invalidate()
	})
	if err := mygo.App.Run(); err != nil {
		slog.Error("MyGo exited", "error", err)
		os.Exit(1)
	}
}
