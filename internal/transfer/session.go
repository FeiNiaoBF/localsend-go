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
		state:             ReceiveAccepted,
	}
	for fileID, meta := range files {
		token, err := randomHex(32)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("generate file token: %w", err)
		}
		result.files[fileID] = &sessionFile{meta: meta, token: token, state: filePending}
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
	if s.canceled || ip != s.senderIP {
		return false
	}
	file, ok := s.files[fileID]
	return ok && tokensEqual(file.token, token)
}

func (s *session) beginUpload(fileID string) (v2.FileMetadata, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceled {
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

// endUpload releases the upload slot and reports how many files are still
// pending. A zero result means the sender may start a new session.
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
	// Completion wins once every file reached a terminal state. This prevents
	// a late cancel from erasing an already completed session while the last
	// upload is still releasing its slot.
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
