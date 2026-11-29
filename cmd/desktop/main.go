//go:build mygo

// MyGo capability spike: native window, app event subscription, file picker,
// receive offer confirmation, send progress/cancel, and state invalidation. Run with:
//
//	go run -tags mygo ./cmd/desktop
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
)

type spike struct {
	mu sync.Mutex

	app               *app.App
	win               *mygo.Window
	cancel            context.CancelFunc
	status            string
	files             []string
	offer             *app.ReceiveSession
	targetRef         string
	targetFingerprint string
	sending           bool
	sendCancel        context.CancelFunc
	sendFile          string
	sendBytes         int64
	sendTotal         int64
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
	// Optional explicit target for manual send-path checks; discovery remains the normal path.
	s.targetRef = os.Getenv("SPIKE_TARGET")
	s.targetFingerprint = os.Getenv("SPIKE_TARGET_FINGERPRINT")
	application, err := app.NewUI(app.UIConfig{
		Alias:           "MyGoSpike",
		ReceiveDir:      filepath.Join(dir, "recv"),
		ReceiveApproval: app.ReceiveApprovalAsk,
		OfferTimeout:    30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("app: %w", err)
	}
	s.app = application
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	slog.Info("spike started", "receive_dir", filepath.Join(dir, "recv"), "port", application.Port())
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
			if event.Err != nil {
				s.status = fmt.Sprintf("receive %s: %v", event.State, event.Err)
			} else {
				s.status = fmt.Sprintf("receive %s", event.State)
			}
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

func (s *spike) sendTo(device app.Device) {
	s.sendToTarget(device.Alias, device.Fingerprint)
}

func (s *spike) sendToTarget(ref, fingerprint string) {
	s.mu.Lock()
	if s.sending {
		s.mu.Unlock()
		return
	}
	files := append([]string(nil), s.files...)
	if len(files) == 0 {
		s.mu.Unlock()
		s.setStatus("pick a file before sending")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.sending = true
	s.sendCancel = cancel
	s.sendFile = ""
	s.sendBytes = 0
	s.sendTotal = 0
	s.status = fmt.Sprintf("resolving %q", ref)
	s.mu.Unlock()
	s.winInvalidate()

	target, err := s.app.ResolveTarget(ctx, ref, fingerprint, 5*time.Second)
	if err != nil {
		s.finishSend(fmt.Sprintf("resolve target: %v", err))
		return
	}
	if _, err := s.app.Send(ctx, target, files, s.onSendEvent); err != nil {
		s.mu.Lock()
		stillSending := s.sending
		s.mu.Unlock()
		if stillSending {
			s.finishSend(fmt.Sprintf("send failed: %v", err))
		}
	}
}

func (s *spike) onSendEvent(event app.SendEvent) {
	s.mu.Lock()
	switch event.State {
	case app.SendPreparing:
		s.status = "send preparing"
	case app.SendUploading:
		s.sendFile = event.FileName
		s.sendBytes = event.Bytes
		s.sendTotal = event.Total
		s.status = fmt.Sprintf("sending %s (%d/%d bytes)", event.FileName, event.Bytes, event.Total)
	case app.SendFileDone:
		s.status = fmt.Sprintf("sent %s (%d bytes)", event.FileName, event.Bytes)
	case app.SendCompleted:
		s.sending = false
		s.sendCancel = nil
		s.status = "send completed"
	case app.SendCancelled:
		s.sending = false
		s.sendCancel = nil
		s.status = "send cancelled"
	case app.SendFailed:
		s.sending = false
		s.sendCancel = nil
		s.status = fmt.Sprintf("send failed: %v", event.Err)
	}
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *spike) finishSend(status string) {
	s.mu.Lock()
	cancel := s.sendCancel
	s.sendCancel = nil
	s.sending = false
	if status != "" {
		s.status = status
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.winInvalidate()
}

func (s *spike) cancelSend() {
	s.mu.Lock()
	cancel := s.sendCancel
	if cancel != nil {
		s.status = "cancelling send"
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.winInvalidate()
}

func (s *spike) view(c *ui.Context) {
	s.mu.Lock()
	status := s.status
	files := append([]string(nil), s.files...)
	offer := s.offer
	devices := s.app.Devices()
	targetRef := s.targetRef
	targetFingerprint := s.targetFingerprint
	sending := s.sending
	sendFile := s.sendFile
	sendBytes := s.sendBytes
	sendTotal := s.sendTotal
	s.mu.Unlock()

	t := c.Theme()
	ui.Column(c).Fill().Padding(22).Gap(12).Children(func() {
		ui.Text(c, "MyGo capability spike").FontSize(24).Bold()
		ui.Text(c, "Native window + app events + file picker + receive confirmation + send progress/cancel").FontSize(13).TextColor(t.TextMuted)
		ui.Text(c, status).Wrap().TextColor(t.TextMuted)

		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c, "Pick files…").Clicked() {
				go s.pickFiles()
			}
			if ui.Button(c, "Refresh devices").Clicked() {
				s.winInvalidate()
			}
		})

		if targetRef != "" {
			ui.Textf(c, "Send target: %s", targetRef).FontSize(13)
			if !sending {
				if ui.Button(c, "Send to target").Clicked() {
					go s.sendToTarget(targetRef, targetFingerprint)
				}
			}
		}

		ui.Text(c, "Nearby devices").FontSize(15).Bold()
		if len(devices) == 0 {
			ui.Text(c, "(none)").TextColor(t.TextMuted)
		}
		for _, device := range devices {
			device := device
			ui.Row(c).Gap(8).Children(func() {
				ui.Textf(c, "%s  %s", device.Alias, s.primaryAddressLabel(device)).FontSize(13)
				if !sending {
					if ui.Button(c, "Send").Clicked() {
						go s.sendTo(device)
					}
				}
			})
		}

		ui.Text(c, "Selected files").FontSize(15).Bold()
		if len(files) == 0 {
			ui.Text(c, "(none)").TextColor(t.TextMuted)
		}
		for _, file := range files {
			ui.Text(c, filepath.Base(file)).FontSize(13)
		}

		if sending {
			ui.Text(c, "Sending").FontSize(15).Bold()
			label := sendFile
			if label == "" {
				label = "(preparing)"
			}
			ui.Textf(c, "%s  %d / %d bytes", label, sendBytes, sendTotal).FontSize(13)
			progress := 0.0
			if sendTotal > 0 {
				progress = float64(sendBytes) / float64(sendTotal)
			}
			ui.Progress(c, progress)
			if ui.Button(c, "Cancel send").Clicked() {
				go s.cancelSend()
			}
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
