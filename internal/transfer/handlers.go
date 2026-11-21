package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func (s *Service) handlePrepareUpload(w http.ResponseWriter, r *http.Request) {
	clearDeadline := setReadDeadline(w, 10*time.Second)
	defer clearDeadline()

	if !s.accepting() {
		http.Error(w, "transfer receive is disabled", http.StatusForbidden)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPrepareBodySize))
	if err != nil {
		http.Error(w, "could not read request body", http.StatusBadRequest)
		return
	}
	request, err := v2.DecodePrepareUpload(body)
	if err != nil {
		http.Error(w, "invalid prepare-upload request", http.StatusBadRequest)
		return
	}
	if len(request.Files) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if len(request.Files) > s.cfg.MaxFiles {
		http.Error(w, "too many files", http.StatusBadRequest)
		return
	}

	var total uint64
	for _, file := range request.Files {
		if file.Size > s.cfg.MaxTotalBytes-total {
			http.Error(w, "session is too large", http.StatusBadRequest)
			return
		}
		total += file.Size
	}

	ip, ok := remoteIP(r)
	if !ok {
		http.Error(w, "invalid remote address", http.StatusBadRequest)
		return
	}
	fingerprint, err := senderFingerprint(r, request.Info)
	if err != nil {
		http.Error(w, "untrusted sender", http.StatusForbidden)
		return
	}
	senderKey := fingerprint
	if senderKey == "" {
		senderKey = ip.String()
	}

	sess, err := s.createSession(ip, senderKey, fingerprint, request.Info.Alias, request.Files)
	switch {
	case errors.Is(err, errSessionActive):
		http.Error(w, "another session is active", http.StatusConflict)
		return
	case errors.Is(err, errTooManySessions):
		http.Error(w, "too many sessions", http.StatusTooManyRequests)
		return
	case errors.Is(err, errClosed):
		http.Error(w, "receiver is shutting down", http.StatusForbidden)
		return
	case err != nil:
		http.Error(w, "could not create session", http.StatusInternalServerError)
		return
	}

	tokens := make(map[string]string, len(sess.files))
	sess.mu.Lock()
	for fileID, file := range sess.files {
		tokens[fileID] = file.token
	}
	sess.mu.Unlock()

	s.emitSessionReceive(sess, ReceiveAccepted)
	s.log.Info("Transfer accepted",
		"session", sess.id,
		"sender", request.Info.Alias,
		"files", len(request.Files),
		"bytes", total,
	)
	writeJSON(w, v2.PrepareUploadResponse{SessionID: sess.id, Files: tokens})
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	sessionID := query.Get("sessionId")
	fileID := query.Get("fileId")
	token := query.Get("token")
	if sessionID == "" || fileID == "" || token == "" {
		http.Error(w, "missing parameters", http.StatusBadRequest)
		return
	}
	if s.isClosed() {
		http.Error(w, "receiver is shutting down", http.StatusForbidden)
		return
	}
	sess := s.session(sessionID)
	if sess == nil {
		http.Error(w, "invalid session or token", http.StatusForbidden)
		return
	}
	ip, ok := remoteIP(r)
	if !ok {
		http.Error(w, "invalid remote address", http.StatusBadRequest)
		return
	}
	if !sess.authorize(ip, fileID, token) {
		http.Error(w, "invalid session or token", http.StatusForbidden)
		return
	}

	select {
	case s.uploadSem <- struct{}{}:
		defer func() { <-s.uploadSem }()
	case <-r.Context().Done():
		return
	case <-sess.ctx.Done():
		http.Error(w, "session was cancelled", http.StatusConflict)
		return
	}

	meta, ok := sess.beginUpload(fileID)
	if !ok {
		http.Error(w, "file is not awaiting upload", http.StatusConflict)
		return
	}
	total := int64(meta.Size)
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFileStarted,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          meta.FileName,
		Total:             total,
	})
	defer func() {
		remaining, done := sess.endUpload()
		if done {
			s.emitSessionReceive(sess, ReceiveSessionDone)
		}
		if remaining == 0 {
			s.removeSenderSession(sess)
		}
	}()

	temp, err := os.CreateTemp(s.dir, ".localsend-*.part")
	if err != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("create temporary file: %w", err))
		http.Error(w, "could not create temporary file", http.StatusInternalServerError)
		return
	}
	tempPath := temp.Name()
	sess.setTemp(fileID, tempPath)
	published := false
	defer func() {
		if published {
			return
		}
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}()

	if err := temp.Chmod(0o644); err != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("prepare temporary file: %w", err))
		http.Error(w, "could not prepare temporary file", http.StatusInternalServerError)
		return
	}

	controller := http.NewResponseController(w)
	defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
	body := &idleTimeoutReader{
		ctx:        sess.ctx,
		body:       r.Body,
		controller: controller,
		timeout:    s.cfg.UploadIdleTimeout,
	}

	hasher := sha256.New()
	progress := &receiveProgressWriter{
		writer: io.MultiWriter(temp, hasher),
		emit: func(bytes int64) {
			if !sess.setProgress(fileID, bytes) {
				return
			}
			s.emitReceive(ReceiveEvent{
				State:             ReceiveFileProgress,
				SessionID:         sess.id,
				SenderAlias:       sess.alias,
				SenderFingerprint: sess.senderFingerprint,
				FileID:            fileID,
				FileName:          meta.FileName,
				Bytes:             bytes,
				Total:             total,
			})
		},
	}
	written, copyErr := io.Copy(progress, io.LimitReader(body, int64(meta.Size)+1))
	if copyErr != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("receive file: %w", copyErr))
		if sess.ctx.Err() != nil {
			http.Error(w, "session was cancelled", http.StatusConflict)
			return
		}
		http.Error(w, "could not receive file", http.StatusInternalServerError)
		return
	}
	if written != int64(meta.Size) {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("file size %d does not match metadata %d", written, meta.Size))
		http.Error(w, "file size does not match metadata", http.StatusBadRequest)
		return
	}
	if meta.SHA256 != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actual, meta.SHA256) {
			s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("checksum mismatch"))
			http.Error(w, "checksum mismatch", http.StatusUnprocessableEntity)
			return
		}
	}
	// A cancel request may arrive after the last read but before the rename.
	// Do not publish a file the sender has already abandoned.
	if sess.ctx.Err() != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("session was cancelled"))
		http.Error(w, "session was cancelled", http.StatusConflict)
		return
	}
	if err := temp.Sync(); err != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("flush file: %w", err))
		http.Error(w, "could not flush file", http.StatusInternalServerError)
		return
	}
	if err := temp.Close(); err != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("close file: %w", err))
		http.Error(w, "could not close file", http.StatusInternalServerError)
		return
	}

	finalPath, err := s.publish(tempPath, meta.FileName)
	if err != nil {
		s.failReceiveFile(sess, fileID, meta.FileName, fmt.Errorf("publish file: %w", err))
		http.Error(w, "could not publish file", http.StatusInternalServerError)
		return
	}
	published = true
	if !sess.complete(fileID, finalPath, meta.Size) {
		_ = os.Remove(finalPath)
		http.Error(w, "session was cancelled", http.StatusConflict)
		return
	}
	s.emitReceive(ReceiveEvent{
		State:             ReceiveFileDone,
		SessionID:         sess.id,
		SenderAlias:       sess.alias,
		SenderFingerprint: sess.senderFingerprint,
		FileID:            fileID,
		FileName:          meta.FileName,
		Bytes:             total,
		Total:             total,
		Path:              finalPath,
	})

	s.log.Info("File received",
		"session", sessionID,
		"file", meta.FileName,
		"bytes", meta.Size,
		"path", finalPath,
	)
	w.WriteHeader(http.StatusOK)
}

func (s *Service) handleCancel(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("sessionId")
	if sessionID == "" {
		http.Error(w, "missing sessionId", http.StatusBadRequest)
		return
	}
	sess := s.session(sessionID)
	if sess != nil && sess.cancelSession(errors.New("cancelled by sender")) {
		s.removeSession(sessionID)
		s.emitSessionReceive(sess, ReceiveCancelled)
		sess.cleanupTemps()
		s.log.Info("Transfer session cancelled", "session", sessionID)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Service) publish(tempPath, name string) (string, error) {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	finalPath, err := uniqueDestination(s.dir, name)
	if err != nil {
		return "", err
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}

func uniqueDestination(dir, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid file name %q", name)
	}
	extension := filepath.Ext(name)
	base := strings.TrimSuffix(name, extension)
	for attempt := range 10000 {
		candidate := name
		if attempt > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", base, attempt, extension)
		}
		path := filepath.Join(dir, candidate)
		_, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return path, nil
		case err != nil:
			return "", err
		}
	}
	return "", fmt.Errorf("no free file name for %q", name)
}

func remoteIP(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return address.Unmap(), true
}

func senderFingerprint(r *http.Request, info v2.DeviceInfo) (string, error) {
	if r.TLS == nil {
		return info.Fingerprint, nil
	}
	if len(r.TLS.PeerCertificates) == 0 {
		return "", fmt.Errorf("client certificate required")
	}
	if err := security.VerifySelfSigned(r.TLS.PeerCertificates[0]); err != nil {
		return "", err
	}
	return security.Fingerprint(r.TLS.PeerCertificates[0].Raw), nil
}

func setReadDeadline(w http.ResponseWriter, timeout time.Duration) func() {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(timeout))
	return func() { _ = controller.SetReadDeadline(time.Time{}) }
}

type idleTimeoutReader struct {
	ctx        context.Context
	body       io.Reader
	controller *http.ResponseController
	timeout    time.Duration
}

func (r *idleTimeoutReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	_ = r.controller.SetReadDeadline(time.Now().Add(r.timeout))
	return r.body.Read(buffer)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(value)
}
