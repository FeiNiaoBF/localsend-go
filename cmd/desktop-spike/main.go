//go:build mygo

// MyGo capability spike: native window, app event subscription, file picker,
// receive offer confirmation, and state invalidation. Run with:
//
//	go run -tags mygo ./cmd/desktop-spike
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
	v2 "localsend-go/internal/protocol/v2"
)

type spike struct {
	mu sync.Mutex

	app    *app.App
	win    *mygo.Window
	cancel context.CancelFunc
	status string
	files  []string
	offer  *app.ReceiveSession
}

func main() {
	s := &spike{}
	if err := s.start(); err != nil {
		slog.Error("start spike", "error", err)
		os.Exit(1)
	}
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { s.stop() })
	mygo.App.WhenReady(func() {
		s.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "MyGo Spike · LocalSend Go",
			Width:   820,
			Height:  620,
			Content: ui.View(s.view),
		})
		s.win.Invalidate()
	})
	if err := mygo.App.Run(); err != nil {
		slog.Error("MyGo exited", "error", err)
		os.Exit(1)
	}
}

func (s *spike) start() error {
	dir, err := os.MkdirTemp("", "localsend-go-mygo-spike-")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}
	s.cancel = func() {}
	s.status = "starting app..."
	application, err := app.New(app.Config{
		Alias:           "MyGoSpike",
		DeviceType:      v2.DeviceHeadless,
		Protocol:        v2.ProtocolHTTP,
		Port:            0,
		MulticastGroup:  netip.MustParseAddr("224.0.0.167"),
		MulticastPort:   v2.DefaultPort,
		IdentityDir:     filepath.Join(dir, "identity"),
		ReceiveDir:      filepath.Join(dir, "recv"),
		ReceiveApproval: app.ReceiveApprovalAsk,
		OfferTimeout:    30 * time.Second,
		Logger:          slog.Default(),
	})
	if err != nil {
		return fmt.Errorf("app: %w", err)
	}
	s.app = application
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.status = fmt.Sprintf("app port %d; waiting for devices", application.Port())
	go func() {
		if err := application.Run(ctx); err != nil {
			s.setStatus(fmt.Sprintf("app stopped: %v", err))
		}
	}()
	go s.watchDevices()
	go s.watchReceive()
	return nil
}

func (s *spike) stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *spike) watchDevices() {
	for range s.app.Events() {
		s.winInvalidate()
	}
}

func (s *spike) watchReceive() {
	for event := range s.app.ReceiveEvents() {
		s.mu.Lock()
		switch event.State {
		case app.ReceiveOffered:
			for _, session := range s.app.Sessions() {
				if session.ID == event.SessionID {
					offer := session
					s.offer = &offer
					break
				}
			}
			if s.offer == nil {
				s.offer = &app.ReceiveSession{ID: event.SessionID, SenderAlias: event.SenderAlias}
			}
			s.status = fmt.Sprintf("incoming offer from %q", event.SenderAlias)
		case app.ReceiveAccepted, app.ReceiveRejected, app.ReceiveCancelled:
			if s.offer != nil && s.offer.ID == event.SessionID {
				s.offer = nil
			}
			s.status = fmt.Sprintf("receive %s: %v", event.State, event.Err)
		}
		s.mu.Unlock()
		s.winInvalidate()
	}
}

func (s *spike) setStatus(status string) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *spike) winInvalidate() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	if win != nil {
		win.Invalidate()
	}
}

func (s *spike) pickFiles() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:   win,
		Title:    "Pick a file to send",
		Multiple: true,
	})
	if err != nil {
		s.setStatus(fmt.Sprintf("file picker: %v", err))
		return
	}
	if len(paths) == 0 {
		s.setStatus("file picker canceled")
		return
	}
	s.mu.Lock()
	s.files = paths
	s.status = fmt.Sprintf("picked %d file(s)", len(paths))
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *spike) answerOffer(accept bool) {
	s.mu.Lock()
	offer := s.offer
	s.mu.Unlock()
	if offer == nil {
		return
	}
	var err error
	if accept {
		err = s.app.AcceptTransfer(offer.ID)
	} else {
		err = s.app.RejectTransfer(offer.ID)
	}
	if err != nil {
		s.setStatus(fmt.Sprintf("offer command: %v", err))
		return
	}
	s.mu.Lock()
	s.offer = nil
	s.mu.Unlock()
	s.setStatus(map[bool]string{true: "accepted offer", false: "rejected offer"}[accept])
}

func (s *spike) view(c *ui.Context) {
	s.mu.Lock()
	status := s.status
	files := append([]string(nil), s.files...)
	offer := s.offer
	devices := s.app.Devices()
	s.mu.Unlock()

	t := c.Theme()
	ui.Column(c).Fill().Padding(22).Gap(12).Children(func() {
		ui.Text(c, "MyGo capability spike").FontSize(24).Bold()
		ui.Text(c, "Native window + app events + file picker + receive confirmation").FontSize(13).TextColor(t.TextMuted)
		ui.Text(c, status).Wrap().TextColor(t.TextMuted)

		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c, "Pick files…").Clicked() {
				go s.pickFiles()
			}
			if ui.Button(c, "Refresh devices").Clicked() {
				s.winInvalidate()
			}
		})

		ui.Text(c, "Nearby devices").FontSize(15).Bold()
		if len(devices) == 0 {
			ui.Text(c, "(none)").TextColor(t.TextMuted)
		}
		for _, device := range devices {
			ui.Textf(c, "%s  %s", device.Alias, s.primaryAddressLabel(device)).FontSize(13)
		}

		ui.Text(c, "Selected files").FontSize(15).Bold()
		if len(files) == 0 {
			ui.Text(c, "(none)").TextColor(t.TextMuted)
		}
		for _, file := range files {
			ui.Text(c, filepath.Base(file)).FontSize(13)
		}

		if offer != nil {
			ui.Textf(c, "Incoming from %q", offer.SenderAlias).FontSize(15).Bold()
			for _, file := range offer.Files {
				ui.Textf(c, "  %s (%d bytes)", file.Name, file.Size).FontSize(13)
			}
			ui.Row(c).Gap(8).Children(func() {
				if ui.PrimaryButton(c, "Accept").Clicked() {
					go s.answerOffer(true)
				}
				if ui.Button(c, "Reject").Clicked() {
					go s.answerOffer(false)
				}
			})
		}

		ui.Text(c, "This is a spike; closing the window cancels app.Run.").FontSize(12).TextColor(t.TextMuted)
	})
}

// PrimaryAddressLabel avoids importing discovery in the spike view.
func (s *spike) primaryAddressLabel(device app.Device) string {
	if address, ok := device.PrimaryAddress(); ok {
		return fmt.Sprintf("%s:%d", address.IP, address.Port)
	}
	return "-"
}
