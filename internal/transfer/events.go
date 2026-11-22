package transfer

import (
	"io"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

// ReceiveState is a notification; reconcile lost events from Sessions().
type ReceiveState string

const (
	ReceiveAccepted     ReceiveState = "accepted"
	ReceiveFileStarted  ReceiveState = "file-started"
	ReceiveFileProgress ReceiveState = "file-progress"
	ReceiveFileDone     ReceiveState = "file-done"
	ReceiveFailed       ReceiveState = "failed"
	ReceiveSessionDone  ReceiveState = "session-done"
	ReceiveCancelled    ReceiveState = "cancelled"
)

// ReceiveEvent is a minimal receive-side event; Sessions() has the full list.
type ReceiveEvent struct {
	State             ReceiveState
	SessionID         string
	SenderAlias       string
	SenderFingerprint string
	FileID            string
	FileName          string
	Bytes             int64
	Total             int64
	Path              string
	Err               error
}

// ReceiveFileState is the state of one file in a receive session snapshot.
type ReceiveFileState string

const (
	ReceiveFileStatePending   ReceiveFileState = "pending"
	ReceiveFileStateUploading ReceiveFileState = "uploading"
	ReceiveFileStateDone      ReceiveFileState = "done"
	ReceiveFileStateFailed    ReceiveFileState = "failed"
)

// ReceiveFile is one file entry in a receive session snapshot.
type ReceiveFile struct {
	ID    string
	Name  string
	Size  uint64
	Bytes int64
	State ReceiveFileState
	Path  string
	Err   error
}

// ReceiveSession is a point-in-time snapshot sorted by start time.
type ReceiveSession struct {
	ID                string
	SenderAlias       string
	SenderFingerprint string
	Files             []ReceiveFile
	State             ReceiveState
	Started           time.Time
	Updated           time.Time
	Err               error
}

// ReceiveEvents returns events; the channel closes with the service.
func (s *Service) ReceiveEvents() <-chan ReceiveEvent {
	return s.events
}

func (s *Service) emitReceive(event ReceiveEvent) {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- event:
	default:
		// Never block file I/O on a slow consumer.
		s.log.Debug("Dropping receive event: event buffer full", "session", event.SessionID, "state", event.State)
	}
}

func (s *Service) acceptReceiveSession(sess *session) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()

	sess.mu.Lock()
	canceled := sess.canceled
	sess.mu.Unlock()
	if canceled {
		return
	}
	s.emitSessionReceive(sess, ReceiveAccepted)
}

func (s *Service) startReceiveFile(sess *session, fileID string) (v2.FileMetadata, bool) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	meta, ok := sess.beginUpload(fileID)
	if !ok {
		return v2.FileMetadata{}, false
	}
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFileStarted,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          meta.FileName,
		Total:             int64(meta.Size),
	})
	return meta, true
}

func (s *Service) progressReceiveFile(sess *session, fileID, name string, total, bytes int64) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	if !sess.setProgress(fileID, bytes) {
		return
	}
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFileProgress,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          name,
		Bytes:             bytes,
		Total:             total,
	})
}

func (s *Service) failReceiveFile(sess *session, fileID, name string, err error) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	if !sess.fail(fileID, err) {
		return
	}
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFailed,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          name,
		Err:               err,
	})
}

func (s *Service) completeReceiveFile(sess *session, fileID, name, finalPath string, total int64) bool {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	if !sess.complete(fileID, finalPath, uint64(total)) {
		return false
	}
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFileDone,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          name,
		Bytes:             total,
		Total:             total,
		Path:              finalPath,
	})
	return true
}

func (s *Service) finishReceiveUpload(sess *session) (remaining int, done bool) {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	remaining, done = sess.endUpload()
	if done {
		s.emitSessionReceive(sess, ReceiveSessionDone)
	}
	return remaining, done
}

func (s *Service) cancelReceiveSession(sess *session, reason error) bool {
	sess.eventMu.Lock()
	defer sess.eventMu.Unlock()
	if !sess.cancelSession(reason) {
		return false
	}
	s.emitSessionReceive(sess, ReceiveCancelled)
	return true
}

// receiveProgressWriter emits at most one progress event per 250 ms or 1 MiB.
type receiveProgressWriter struct {
	writer    io.Writer
	emit      func(int64)
	last      time.Time
	lastBytes int64
	bytes     int64
}

func (w *receiveProgressWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.bytes += int64(n)
	if n > 0 && (w.last.IsZero() || time.Since(w.last) >= 250*time.Millisecond || w.bytes-w.lastBytes >= 1<<20) {
		w.last = time.Now()
		w.lastBytes = w.bytes
		w.emit(w.bytes)
	}
	return n, err
}

func (s *Service) closeReceiveEvents() {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	if s.eventsClosed {
		return
	}
	s.eventsClosed = true
	close(s.events)
}

func (s *Service) emitSessionReceive(sess *session, state ReceiveState) {
	sess.mu.Lock()
	stateErr := sess.stateErr
	sess.mu.Unlock()
	s.emitReceive(ReceiveEvent{
		State:             state,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		Err:               stateErr,
	})
}
