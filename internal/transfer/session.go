package transfer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

type fileState int

const (
	filePending fileState = iota
	fileUploading
	fileDone
	fileFailed
)

type sessionFile struct {
	meta      v2.FileMetadata
	token     string
	state     fileState
	tempPath  string
	finalPath string
	received  uint64
	err       error
}

type session struct {
	id                string
	senderKey         string
	senderFingerprint string
	senderIP          netip.Addr
	alias             string
	createdAt         time.Time
	lastActivity      time.Time
	ctx               context.Context
	cancel            context.CancelFunc

	mu        sync.Mutex
	eventMu   sync.Mutex // serializes session state transitions with event delivery
	files     map[string]*sessionFile
	remaining int
	active    int
	canceled  bool
	state     ReceiveState
	stateErr  error

	decision     chan struct{}
	decisionOnce sync.Once
}

func newSession(senderIP netip.Addr, senderKey, senderFingerprint, alias string, files map[string]v2.FileMetadata) (*session, error) {
	id, err := randomHex(16)
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}
	now := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	result := &session{
		id:                id,
		senderKey:         senderKey,
		senderFingerprint: senderFingerprint,
		senderIP:          senderIP,
		alias:             alias,
		createdAt:         now,
		lastActivity:      now,
		ctx:               ctx,
		cancel:            cancel,
		files:             make(map[string]*sessionFile, len(files)),
		remaining:         len(files),
		state:             ReceiveOffered,
		decision:          make(chan struct{}),
	}
	for fileID, meta := range files {
		result.files[fileID] = &sessionFile{meta: meta, state: filePending}
	}
	return result, nil
}

func randomHex(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func tokensEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func (s *session) expired(now time.Time, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active == 0 && !s.canceled && now.Sub(s.lastActivity) >= ttl
}

func (s *session) isDone() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remaining == 0 && s.active == 0
}

func (s *session) authorize(ip netip.Addr, fileID, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceled || (s.state != ReceiveAccepted && s.state != ReceiveSessionDone) || ip != s.senderIP {
		return false
	}
	file, ok := s.files[fileID]
	return ok && tokensEqual(file.token, token)
}

func (s *session) beginUpload(fileID string) (v2.FileMetadata, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceled || s.state != ReceiveAccepted {
		return v2.FileMetadata{}, false
	}
	file, ok := s.files[fileID]
	if !ok || file.state != filePending {
		return v2.FileMetadata{}, false
	}
	file.state = fileUploading
	file.err = nil
	file.received = 0
	s.active++
	s.lastActivity = time.Now()
	return file.meta, true
}

func (s *session) accept() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != ReceiveOffered || s.canceled {
		return nil, ErrOfferNotPending
	}
	tokens := make(map[string]string, len(s.files))
	for fileID, file := range s.files {
		token, err := randomHex(32)
		if err != nil {
			return nil, fmt.Errorf("generate file token: %w", err)
		}
		file.token = token
		tokens[fileID] = token
	}
	s.state = ReceiveAccepted
	s.lastActivity = time.Now()
	return tokens, nil
}

func (s *session) reject(reason error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != ReceiveOffered || s.canceled {
		return false
	}
	s.canceled = true
	s.state = ReceiveRejected
	s.stateErr = reason
	s.cancel()
	return true
}

func (s *session) signalDecision() {
	s.decisionOnce.Do(func() { close(s.decision) })
}

func (s *session) tokens() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != ReceiveAccepted {
		return nil
	}
	tokens := make(map[string]string, len(s.files))
	for fileID, file := range s.files {
		tokens[fileID] = file.token
	}
	return tokens
}

func (s *session) setProgress(fileID string, received int64) bool {
	if received < 0 {
		received = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file, ok := s.files[fileID]
	if !ok || s.canceled || file.state != fileUploading {
		return false
	}
	file.received = uint64(received)
	s.lastActivity = time.Now()
	return true
}

func (s *session) setTemp(fileID, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if file, ok := s.files[fileID]; ok {
		file.tempPath = path
	}
}

func (s *session) complete(fileID, finalPath string, received uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceled {
		return false
	}
	file, ok := s.files[fileID]
	if !ok || file.state != fileUploading {
		return false
	}
	file.state = fileDone
	file.finalPath = finalPath
	file.received = received
	file.tempPath = ""
	s.remaining--
	s.lastActivity = time.Now()
	return true
}

func (s *session) fail(fileID string, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, ok := s.files[fileID]
	if !ok || s.canceled || file.state != fileUploading {
		return false
	}
	file.state = fileFailed
	file.err = err
	file.tempPath = ""
	s.remaining--
	s.lastActivity = time.Now()
	return true
}

// endUpload releases an upload slot and reports whether the session is complete.
func (s *session) endUpload() (remaining int, done bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active > 0 {
		s.active--
	}
	s.lastActivity = time.Now()
	if s.remaining == 0 && s.active == 0 && !s.canceled && s.state != ReceiveSessionDone {
		s.state = ReceiveSessionDone
		return 0, true
	}
	return s.remaining, false
}

func (s *session) cancelSession(reason error) bool {
	s.mu.Lock()
	// Completion wins over a late cancel while the last upload releases its slot.
	if s.canceled || s.state == ReceiveSessionDone || s.remaining == 0 {
		s.mu.Unlock()
		return false
	}
	s.canceled = true
	s.state = ReceiveCancelled
	s.stateErr = reason
	s.mu.Unlock()
	s.cancel()
	return true
}

func (s *session) cleanupTemps() {
	s.mu.Lock()
	paths := make([]string, 0, len(s.files))
	for _, file := range s.files {
		if file.tempPath != "" {
			paths = append(paths, file.tempPath)
			file.tempPath = ""
		}
	}
	s.mu.Unlock()
	for _, path := range paths {
		_ = os.Remove(path)
	}
}
