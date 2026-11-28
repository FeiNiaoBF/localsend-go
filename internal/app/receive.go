package app

import "errors"

// ErrReceiveDisabled is returned by receive commands when the app was created
// without a receive directory.
var ErrReceiveDisabled = errors.New("receive is disabled")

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
