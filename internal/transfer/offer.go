package transfer

import (
	"context"
	"errors"
	"time"
)

// ErrOfferTimeout is returned by AcceptSession/RejectSession when the offer is
// no longer awaiting a decision.
var ErrOfferTimeout = errors.New("receive offer timed out")

func (s *Service) emitOfferedSession(sess *session) bool {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()

	sess.mu.Lock()
	available := sess.state == ReceiveOffered && !sess.canceled
	sess.mu.Unlock()
	if !available {
		return false
	}
	s.emitSessionReceive(sess, ReceiveOffered)
	return true
}

func (s *Service) acceptOfferedSession(sess *session) (map[string]string, error) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()

	tokens, err := sess.accept()
	if err != nil {
		return nil, err
	}
	s.emitSessionReceive(sess, ReceiveAccepted)
	sess.signalDecision()
	return tokens, nil
}

func (s *Service) rejectOfferedSession(sess *session, reason error, state ReceiveState) bool {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()

	var changed bool
	if state == ReceiveRejected {
		changed = sess.reject(reason)
	} else {
		changed = sess.cancelSession(reason)
	}
	if !changed {
		return false
	}
	s.emitSessionReceive(sess, state)
	sess.signalDecision()
	return true
}

// AcceptSession accepts a pending offer. It does not expose tokens; the waiting
// prepare-upload handler reads them from the session after this returns.
func (s *Service) AcceptSession(sessionID string) error {
	sess := s.session(sessionID)
	if sess == nil {
		return ErrOfferNotFound
	}
	if _, err := s.acceptOfferedSession(sess); err != nil {
		return err
	}
	return nil
}

// RejectSession rejects a pending offer and removes it from the live snapshot.
func (s *Service) RejectSession(sessionID string) error {
	sess := s.session(sessionID)
	if sess == nil {
		return ErrOfferNotFound
	}
	if !s.rejectOfferedSession(sess, errors.New("rejected by receiver"), ReceiveRejected) {
		return ErrOfferNotPending
	}
	s.removeSession(sessionID)
	sess.cleanupTemps()
	return nil
}

// CancelSession cancels an accepted session; offered sessions must be rejected
// through RejectSession. Completed sessions are not cancellable.
func (s *Service) CancelSession(sessionID string) error {
	sess := s.session(sessionID)
	if sess == nil {
		return ErrSessionNotFound
	}

	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()

	sess.mu.Lock()
	state := sess.state
	sess.mu.Unlock()
	switch state {
	case ReceiveOffered:
		return ErrSessionNotActive
	case ReceiveRejected, ReceiveCancelled, ReceiveSessionDone:
		return ErrSessionNotActive
	}
	if !sess.cancelSession(errors.New("cancelled by receiver")) {
		return ErrSessionNotActive
	}
	s.emitSessionReceive(sess, ReceiveCancelled)
	sess.signalDecision()
	s.removeSession(sessionID)
	sess.cleanupTemps()
	return nil
}

func (s *Service) waitForOffer(ctx context.Context, sess *session) (map[string]string, error) {
	timer := time.NewTimer(s.cfg.OfferTimeout)
	defer timer.Stop()

	select {
	case <-sess.decision:
		tokens := sess.tokens()
		if tokens == nil {
			return nil, ErrOfferNotPending
		}
		return tokens, nil
	case <-timer.C:
		if s.rejectOfferedSession(sess, ErrOfferTimeout, ReceiveCancelled) {
			s.removeSession(sess.id)
			return nil, ErrOfferTimeout
		}
		tokens := sess.tokens()
		if tokens != nil {
			return tokens, nil
		}
		return nil, ErrOfferNotPending
	case <-ctx.Done():
		if s.rejectOfferedSession(sess, ctx.Err(), ReceiveCancelled) {
			s.removeSession(sess.id)
		}
		return nil, ctx.Err()
	case <-s.done:
		if s.rejectOfferedSession(sess, errClosed, ReceiveCancelled) {
			s.removeSession(sess.id)
		}
		return nil, errClosed
	}
}
