package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"localsend-go/internal/app"
)

var askReconcileInterval = 500 * time.Millisecond

// receiveAsker is the app surface used by the CLI ask loop. Keeping it narrow
// makes the prompt testable without starting a server.
type receiveAsker interface {
	ReceiveEvents() <-chan app.ReceiveEvent
	Sessions() []app.ReceiveSession
	AcceptTransfer(string) error
	RejectTransfer(string) error
}

// runAskPrompt consumes receive offers and prompts on the supplied reader. It
// exits when ctx is cancelled or the receive event channel closes.
func runAskPrompt(ctx context.Context, receiver receiveAsker, input io.Reader, output io.Writer) {
	lines := make(chan string)
	go readAskLines(ctx, input, lines)

	var queue []app.ReceiveEvent
	var current string
	prompted := false
	inputClosed := false
	ticker := time.NewTicker(askReconcileInterval)
	defer ticker.Stop()

	for {
		if !prompted && len(queue) > 0 {
			current = queue[0].SessionID
			printOffer(receiver, queue[0], output)
			prompted = true
		}

		select {
		case event, ok := <-receiver.ReceiveEvents():
			if !ok {
				return
			}
			switch event.State {
			case app.ReceiveOffered:
				if inputClosed {
					if err := receiver.RejectTransfer(event.SessionID); err != nil {
						fmt.Fprintf(output, "reject offer %s: %v\n", event.SessionID, err)
					}
					continue
				}
				if !hasSession(queue, event.SessionID) {
					queue = append(queue, event)
				}
			case app.ReceiveAccepted, app.ReceiveRejected, app.ReceiveCancelled:
				queue = removeSession(queue, event.SessionID)
				if current == event.SessionID {
					if event.State != app.ReceiveAccepted {
						fmt.Fprintf(output, "Offer %s ended", event.SessionID)
						if event.Err != nil {
							fmt.Fprintf(output, ": %v", event.Err)
						}
						fmt.Fprintln(output)
					}
					current = ""
					prompted = false
				}
			}
		case line, ok := <-lines:
			if !ok {
				lines = nil
				inputClosed = true
				if len(queue) > 0 {
					for _, offer := range queue {
						if err := receiver.RejectTransfer(offer.SessionID); err != nil {
							fmt.Fprintf(output, "reject offer %s: %v\n", offer.SessionID, err)
						}
					}
					queue = nil
					current = ""
					prompted = false
					fmt.Fprintln(output, "stdin closed; pending offers rejected")
				}
				continue
			}
			if !prompted {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				if err := receiver.AcceptTransfer(current); err != nil {
					fmt.Fprintf(output, "accept offer %s: %v\n", current, err)
				} else {
					fmt.Fprintf(output, "Accepted %s\n", current)
				}
				queue = removeSession(queue, current)
				current = ""
				prompted = false
			case "n", "no", "":
				if err := receiver.RejectTransfer(current); err != nil {
					fmt.Fprintf(output, "reject offer %s: %v\n", current, err)
				} else {
					fmt.Fprintf(output, "Rejected %s\n", current)
				}
				queue = removeSession(queue, current)
				current = ""
				prompted = false
			default:
				fmt.Fprintln(output, "Please answer y or n.")
			}
		case <-ticker.C:
			queue, current, prompted = reconcileOffers(receiver, queue, current, prompted, inputClosed, output)
		case <-ctx.Done():
			return
		}
	}
}

// reconcileOffers uses Sessions(), the authoritative snapshot, to recover an
// offered event dropped by the bounded event channel and to retire timed-out
// offers whose terminal event was also dropped.
func reconcileOffers(receiver receiveAsker, queue []app.ReceiveEvent, current string, prompted, inputClosed bool, output io.Writer) ([]app.ReceiveEvent, string, bool) {
	offered := make(map[string]app.ReceiveEvent)
	offeredOrder := make([]app.ReceiveEvent, 0)
	for _, session := range receiver.Sessions() {
		if session.State != app.ReceiveOffered {
			continue
		}
		offer := app.ReceiveEvent{
			State:             app.ReceiveOffered,
			SessionID:         session.ID,
			SenderAlias:       session.SenderAlias,
			SenderFingerprint: session.SenderFingerprint,
		}
		offered[session.ID] = offer
		offeredOrder = append(offeredOrder, offer)
	}

	if inputClosed {
		for _, offer := range offeredOrder {
			if err := receiver.RejectTransfer(offer.SessionID); err != nil {
				fmt.Fprintf(output, "reject offer %s: %v\n", offer.SessionID, err)
			}
		}
		return nil, "", false
	}

	if prompted && current != "" {
		if _, ok := offered[current]; !ok {
			fmt.Fprintf(output, "Offer %s ended\n", current)
			current = ""
			prompted = false
		}
	}

	filtered := queue[:0]
	present := make(map[string]bool, len(queue)+1)
	if current != "" {
		present[current] = true
	}
	for _, offer := range queue {
		if _, ok := offered[offer.SessionID]; ok {
			filtered = append(filtered, offer)
			present[offer.SessionID] = true
		}
	}
	for _, offer := range offeredOrder {
		if !present[offer.SessionID] {
			filtered = append(filtered, offer)
			present[offer.SessionID] = true
		}
	}
	return filtered, current, prompted
}

func readAskLines(ctx context.Context, input io.Reader, lines chan<- string) {
	defer close(lines)
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		select {
		case lines <- scanner.Text():
		case <-ctx.Done():
			return
		}
	}
}

func hasSession(queue []app.ReceiveEvent, sessionID string) bool {
	for _, offer := range queue {
		if offer.SessionID == sessionID {
			return true
		}
	}
	return false
}

func removeSession(queue []app.ReceiveEvent, sessionID string) []app.ReceiveEvent {
	result := queue[:0]
	for _, offer := range queue {
		if offer.SessionID != sessionID {
			result = append(result, offer)
		}
	}
	return result
}

func printOffer(receiver receiveAsker, offer app.ReceiveEvent, output io.Writer) {
	fmt.Fprintf(output, "Incoming transfer from %q\n", offer.SenderAlias)
	for _, session := range receiver.Sessions() {
		if session.ID != offer.SessionID {
			continue
		}
		for _, file := range session.Files {
			fmt.Fprintf(output, "  %s (%s)\n", file.Name, formatSize(file.Size))
		}
		break
	}
	fmt.Fprint(output, "Accept? [y/N]: ")
}

func formatSize(size uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case size >= gb:
		return fmt.Sprintf("%.1f GB", float64(size)/gb)
	case size >= mb:
		return fmt.Sprintf("%.1f MB", float64(size)/mb)
	case size >= kb:
		return fmt.Sprintf("%.1f KB", float64(size)/kb)
	default:
		return fmt.Sprintf("%d B", size)
	}
}
