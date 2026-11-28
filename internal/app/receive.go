package app

import (
	"errors"

	"localsend-go/internal/transfer"
)

var (
	// ErrReceiveDisabled is returned when the app has no receive directory.
	ErrReceiveDisabled = errors.New("receive is disabled")
	// ErrReceiveOfferNotFound means the offered session is absent or terminal.
	ErrReceiveOfferNotFound = transfer.ErrOfferNotFound
	// ErrReceiveOfferNotPending means the offer is no longer awaiting a decision.
	ErrReceiveOfferNotPending = transfer.ErrOfferNotPending
	// ErrReceiveSessionNotFound means the receive session ID is unknown.
	ErrReceiveSessionNotFound = transfer.ErrSessionNotFound
	// ErrReceiveSessionNotActive means the session cannot be cancelled.
	ErrReceiveSessionNotActive = transfer.ErrSessionNotActive
)

// AcceptTransfer accepts a pending offer and lets its prepare-upload return
// tokens. The caller does not receive the tokens.
func (a *App) AcceptTransfer(sessionID string) error {
	if a.transfer == nil {
		return ErrReceiveDisabled
	}
	return a.transfer.AcceptSession(sessionID)
}

// RejectTransfer rejects a pending offer.
func (a *App) RejectTransfer(sessionID string) error {
	if a.transfer == nil {
		return ErrReceiveDisabled
	}
	return a.transfer.RejectSession(sessionID)
}

// CancelReceive cancels an accepted receive session and cleans incomplete files.
func (a *App) CancelReceive(sessionID string) error {
	if a.transfer == nil {
		return ErrReceiveDisabled
	}
	return a.transfer.CancelSession(sessionID)
}
