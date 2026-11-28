// Package transfer implements the LocalSend v2.2 upload API.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

const (
	defaultMaxFiles          = 4096
	defaultMaxTotalBytes     = 1 << 40 // 1 TiB sanity bound for one session
	defaultMaxSessions       = 64
	defaultSessionTTL        = 10 * time.Minute
	defaultUploadIdleTimeout = 30 * time.Second
	defaultOfferTimeout      = 30 * time.Second
	maxPrepareBodySize       = 4 << 20
	maxConcurrentUploads     = 8
)

// ApprovalMode controls prepare-upload authorization.
type ApprovalMode string

const (
	ApprovalDeny ApprovalMode = "deny"
	ApprovalAuto ApprovalMode = "auto"
	ApprovalAsk  ApprovalMode = "ask"
)

var (
	errClosed          = errors.New("transfer service is closed")
	errSessionActive   = errors.New("sender already has an active session")
	errTooManySessions = errors.New("too many active sessions")
	errNotAccepting    = errors.New("transfer receive is disabled")

	// ErrOfferNotFound means the session is absent or already terminal.
	ErrOfferNotFound = errors.New("receive offer not found")
	// ErrOfferNotPending means the session exists but is not awaiting a decision.
	ErrOfferNotPending = errors.New("receive offer is not pending")
	// ErrSessionNotFound means no receive session has the given ID.
	ErrSessionNotFound = errors.New("receive session not found")
	// ErrSessionNotActive means the session cannot be cancelled in its current state.
	ErrSessionNotActive = errors.New("receive session is not active")
)

// Config controls the receive service.
type Config struct {
	ReceiveDir string
	// Accept is the legacy auto/deny switch. When Approval is set, it wins.
	Accept bool
	// Approval is deny, auto, or ask. Empty derives deny/auto from Accept.
	Approval ApprovalMode
	// OfferTimeout bounds how long an ask-mode prepare waits for a decision.
	OfferTimeout      time.Duration
	MaxFiles          int
	MaxTotalBytes     uint64
	MaxSessions       int
	SessionTTL        time.Duration
	UploadIdleTimeout time.Duration
	Logger            *slog.Logger
}

// Service owns receive sessions and their incomplete files.
type Service struct {
	cfg Config
	log *slog.Logger
	dir string

	mu       sync.Mutex
	sessions map[string]*session
	bySender map[string]*session
	closed   bool

	events       chan ReceiveEvent
	emitMu       sync.Mutex
	eventsClosed bool

	uploadSem chan struct{}
	publishMu sync.Mutex
	done      chan struct{}
	closeOnce sync.Once
}

// New validates the configuration and creates the receive directory.
func New(cfg Config) (*Service, error) {
	if cfg.ReceiveDir == "" {
		return nil, fmt.Errorf("receive directory must not be empty")
	}
	if cfg.MaxFiles <= 0 {
		cfg.MaxFiles = defaultMaxFiles
	}
	if cfg.MaxTotalBytes == 0 {
		cfg.MaxTotalBytes = defaultMaxTotalBytes
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = defaultMaxSessions
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = defaultSessionTTL
	}
	if cfg.UploadIdleTimeout <= 0 {
		cfg.UploadIdleTimeout = defaultUploadIdleTimeout
	}
	if cfg.OfferTimeout <= 0 {
		cfg.OfferTimeout = defaultOfferTimeout
	}
	if cfg.Approval != "" && !cfg.Approval.valid() {
		return nil, fmt.Errorf("invalid approval mode %q", cfg.Approval)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	dir, err := filepath.Abs(cfg.ReceiveDir)
	if err != nil {
		return nil, fmt.Errorf("resolve receive directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create receive directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat receive directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("receive path %s is not a directory", dir)
	}

	return &Service{
		cfg:       cfg,
		log:       cfg.Logger,
		dir:       dir,
		sessions:  make(map[string]*session),
		bySender:  make(map[string]*session),
		events:    make(chan ReceiveEvent, 64),
		uploadSem: make(chan struct{}, maxConcurrentUploads),
		done:      make(chan struct{}),
	}, nil
}

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+v2.PrepareUploadPath, s.handlePrepareUpload)
	mux.HandleFunc("POST "+v2.UploadPath, s.handleUpload)
	mux.HandleFunc("POST "+v2.CancelPath, s.handleCancel)
}

// Run expires idle sessions until cancellation.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cleanupInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Close()
			return nil
		case <-s.done:
			return nil
		case now := <-ticker.C:
			s.expire(now)
		}
	}
}

// Close cancels sessions and removes incomplete files; it is idempotent.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		sessions := make([]*session, 0, len(s.sessions))
		for _, sess := range s.sessions {
			sessions = append(sessions, sess)
		}
		s.sessions = make(map[string]*session)
		s.bySender = make(map[string]*session)
		s.mu.Unlock()

		close(s.done)
		for _, sess := range sessions {
			s.cancelReceiveSession(sess, errClosed)
			sess.cleanupTemps()
		}
		s.closeReceiveEvents()
	})
}

func (s *Service) cleanupInterval() time.Duration {
	interval := s.cfg.SessionTTL / 4
	if interval < time.Second {
		return time.Second
	}
	if interval > time.Minute {
		return time.Minute
	}
	return interval
}

func (s *Service) expire(now time.Time) {
	var expired []*session
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	for id, sess := range s.sessions {
		if !sess.expired(now, s.cfg.SessionTTL) {
			continue
		}
		delete(s.sessions, id)
		if s.bySender[sess.senderKey] == sess {
			delete(s.bySender, sess.senderKey)
		}
		expired = append(expired, sess)
	}
	s.mu.Unlock()

	for _, sess := range expired {
		s.cancelReceiveSession(sess, fmt.Errorf("session expired"))
		sess.cleanupTemps()
		s.log.Debug("Transfer session expired", "session", sess.id)
	}
}

func (m ApprovalMode) valid() bool {
	switch m {
	case ApprovalDeny, ApprovalAuto, ApprovalAsk:
		return true
	default:
		return false
	}
}

func (s *Service) approvalMode() ApprovalMode {
	if s.cfg.Approval != "" {
		return s.cfg.Approval
	}
	if s.cfg.Accept {
		return ApprovalAuto
	}
	return ApprovalDeny
}

func (s *Service) prepareAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.approvalMode() != ApprovalDeny
}

func (s *Service) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Service) session(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Service) createSession(ip netip.Addr, senderKey, senderFingerprint, alias string, files map[string]v2.FileMetadata) (*session, error) {
	sess, err := newSession(ip, senderKey, senderFingerprint, alias, files)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		sess.cancel()
		return nil, errClosed
	}
	if existing := s.bySender[senderKey]; existing != nil {
		if !existing.isDone() {
			sess.cancel()
			return nil, errSessionActive
		}
		delete(s.bySender, senderKey)
	}
	if len(s.sessions) >= s.cfg.MaxSessions {
		sess.cancel()
		return nil, errTooManySessions
	}
	s.sessions[sess.id] = sess
	s.bySender[senderKey] = sess
	return sess, nil
}

func (s *Service) removeSession(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	if sess == nil {
		return nil
	}
	delete(s.sessions, id)
	if s.bySender[sess.senderKey] == sess {
		delete(s.bySender, sess.senderKey)
	}
	return sess
}

func (s *Service) removeSenderSession(sess *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bySender[sess.senderKey] == sess {
		delete(s.bySender, sess.senderKey)
	}
}
