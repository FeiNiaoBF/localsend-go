package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

const testSenderIP = "192.168.1.20:40000"

func TestPrepareUploadStatus(t *testing.T) {
	tests := []struct {
		name       string
		cfg        Config
		files      map[string]v2.FileMetadata
		info       *v2.DeviceInfo
		rawBody    []byte
		wantStatus int
	}{
		{
			name:       "approval denied",
			cfg:        Config{Approval: ApprovalDeny},
			files:      map[string]v2.FileMetadata{},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "malformed json",
			cfg:        Config{Accept: true},
			rawBody:    []byte("not-json"),
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "empty file list",
			cfg:        Config{Accept: true},
			files:      map[string]v2.FileMetadata{},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "too many files",
			cfg:  Config{Accept: true, MaxFiles: 1},
			files: map[string]v2.FileMetadata{
				"a": {ID: "a", FileName: "a.txt", Size: 1},
				"b": {ID: "b", FileName: "b.txt", Size: 1},
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "session too large",
			cfg:  Config{Accept: true, MaxTotalBytes: 10},
			files: map[string]v2.FileMetadata{
				"a": {ID: "a", FileName: "a.txt", Size: 11},
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "path traversal",
			cfg:  Config{Accept: true},
			files: map[string]v2.FileMetadata{
				"a": {ID: "a", FileName: "../evil", Size: 1},
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "zero info port",
			cfg:  Config{Accept: true},
			files: map[string]v2.FileMetadata{
				"a": {ID: "a", FileName: "a.txt", Size: 1},
			},
			info:       func() *v2.DeviceInfo { info := prepareInfo("sender"); info.Port = 0; return &info }(),
			wantStatus: http.StatusBadRequest,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, mux, _ := newTestService(t, test.cfg)
			body := test.rawBody
			if body == nil {
				info := prepareInfo("sender")
				if test.info != nil {
					info = *test.info
				}
				body = marshalPrepareWithInfo(t, info, test.files)
			}
			response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, body, testSenderIP)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.wantStatus, response.Body.String())
			}
		})
	}
}

func TestPrepareUploadSessionLimits(t *testing.T) {
	t.Run("active session from the same sender", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		files := singleFile("a.txt", 1)
		if response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("first status = %d, want 200", response.Code)
		}
		response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
		if response.Code != http.StatusConflict {
			t.Fatalf("second status = %d, want 409", response.Code)
		}
	})

	t.Run("too many sessions", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true, MaxSessions: 1})
		files := singleFile("a.txt", 1)
		if response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "one", files), testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("first status = %d, want 200", response.Code)
		}
		response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "two", files), testSenderIP)
		if response.Code != http.StatusTooManyRequests {
			t.Fatalf("second status = %d, want 429", response.Code)
		}
	})

	t.Run("completed session releases the sender", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		content := []byte("x")
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "a.txt", Size: 1, SHA256: checksum(content)},
		}
		first := prepareFiles(t, mux, "sender", files)
		if upload := uploadFile(t, mux, first.SessionID, "file", first.Files["file"], content, testSenderIP); upload.Code != http.StatusOK {
			t.Fatalf("upload status = %d, want 200", upload.Code)
		}
		if response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("second prepare status = %d, want 200", response.Code)
		}
	})
}

func TestReceiveFile(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{name: "small", content: []byte("hello localsend")},
		{name: "empty", content: nil},
		{name: "large", content: bytes.Repeat([]byte("0123456789"), 200000)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, mux, dir := newTestService(t, Config{Accept: true})
			name := test.name + ".bin"
			files := map[string]v2.FileMetadata{
				"file": {
					ID:       "file",
					FileName: name,
					Size:     uint64(len(test.content)),
					SHA256:   checksum(test.content),
				},
			}
			prepared := prepareFiles(t, mux, "sender", files)
			response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], test.content, testSenderIP)
			if response.Code != http.StatusOK {
				t.Fatalf("upload status = %d; body: %s", response.Code, response.Body.String())
			}
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, test.content) {
				t.Errorf("content differs: got %d bytes, want %d", len(got), len(test.content))
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func TestReceiveFileKeepsExistingNames(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	for _, content := range [][]byte{[]byte("first"), []byte("second")} {
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "dup.txt", Size: uint64(len(content)), SHA256: checksum(content)},
		}
		prepared := prepareFiles(t, mux, "sender", files)
		if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("upload status = %d", response.Code)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "dup.txt")); err != nil || string(got) != "first" {
		t.Fatalf("dup.txt = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "dup (1).txt")); err != nil || string(got) != "second" {
		t.Fatalf("dup (1).txt = %q, %v", got, err)
	}
}

func TestUploadRejects(t *testing.T) {
	t.Run("missing parameters", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		if response := doRequest(mux, http.MethodPost, v2.UploadPath, nil, testSenderIP); response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", response.Code)
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		_, mux, dir := newTestService(t, Config{Accept: true})
		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		response := uploadFile(t, mux, prepared.SessionID, "file", "wrong-token", []byte("x"), testSenderIP)
		if response.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", response.Code)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("different sender IP", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("x"), "192.168.1.99:40000")
		if response.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", response.Code)
		}
	})

	t.Run("unknown session", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		if response := uploadFile(t, mux, "missing", "file", "token", []byte("x"), testSenderIP); response.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", response.Code)
		}
	})

	t.Run("duplicate upload", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		content := []byte("abc")
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "a.txt", Size: 3, SHA256: checksum(content)},
		}
		prepared := prepareFiles(t, mux, "sender", files)
		if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("first status = %d, want 200", response.Code)
		}
		if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP); response.Code != http.StatusConflict {
			t.Fatalf("second status = %d, want 409", response.Code)
		}
	})

	t.Run("size mismatch", func(t *testing.T) {
		for _, body := range [][]byte{[]byte("ab"), []byte("abcd")} {
			_, mux, dir := newTestService(t, Config{Accept: true})
			prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 3))
			response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], body, testSenderIP)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", response.Code)
			}
			if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
				t.Fatalf("file was published despite size mismatch: %v", err)
			}
			assertNoTempFiles(t, dir)
		}
	})

	t.Run("checksum mismatch", func(t *testing.T) {
		_, mux, dir := newTestService(t, Config{Accept: true})
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "a.txt", Size: 3, SHA256: checksum([]byte("abc"))},
		}
		prepared := prepareFiles(t, mux, "sender", files)
		response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("abd"), testSenderIP)
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", response.Code)
		}
		if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
			t.Fatalf("file was published despite checksum mismatch: %v", err)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("unknown file id", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		response := uploadFile(t, mux, prepared.SessionID, "other", prepared.Files["file"], []byte("x"), testSenderIP)
		if response.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", response.Code)
		}
	})
}

func TestCancelAndExpiry(t *testing.T) {
	t.Run("unknown session is acknowledged", func(t *testing.T) {
		_, mux, _ := newTestService(t, Config{Accept: true})
		response := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId=missing", nil, testSenderIP)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.Code)
		}
	})

	t.Run("cancel removes an accepted session", func(t *testing.T) {
		service, mux, dir := newTestService(t, Config{Accept: true})
		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		response := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+url.QueryEscape(prepared.SessionID), nil, testSenderIP)
		if response.Code != http.StatusOK {
			t.Fatalf("cancel status = %d, want 200", response.Code)
		}
		if upload := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("x"), testSenderIP); upload.Code != http.StatusForbidden {
			t.Fatalf("upload after cancel = %d, want 403", upload.Code)
		}
		if sessions := service.Sessions(); len(sessions) != 0 {
			t.Fatalf("cancelled session remains: %#v", sessions)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("idle session expires", func(t *testing.T) {
		service, mux, _ := newTestService(t, Config{Accept: true, SessionTTL: 20 * time.Millisecond})
		events := service.ReceiveEvents()
		ctx, cancel := context.WithCancel(context.Background())
		runErr := make(chan error, 1)
		go func() { runErr <- service.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-runErr; err != nil {
				t.Errorf("Run() error = %v", err)
			}
		})

		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		_ = waitReceiveState(t, events, ReceiveAccepted)
		_ = waitReceiveState(t, events, ReceiveCancelled)
		response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("x"), testSenderIP)
		if response.Code != http.StatusForbidden {
			t.Fatalf("upload after expiry = %d, want 403", response.Code)
		}
		if sessions := service.Sessions(); len(sessions) != 0 {
			t.Fatalf("expired session remains: %#v", sessions)
		}
	})
}

func TestReceiveEventsAndSnapshot(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		service, mux, dir := newTestService(t, Config{Accept: true})
		events := service.ReceiveEvents()
		content := []byte("receive events")
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "events.txt", Size: uint64(len(content)), SHA256: checksum(content)},
		}
		prepared := prepareFiles(t, mux, "sender", files)
		accepted := waitReceiveState(t, events, ReceiveAccepted)
		if accepted.SessionID != prepared.SessionID || accepted.SenderAlias != "sender" || accepted.SenderFingerprint != "sender" {
			t.Fatalf("accepted = %#v", accepted)
		}
		if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("upload status = %d", response.Code)
		}

		var states []ReceiveState
		for {
			event := waitReceiveEvent(t, events)
			states = append(states, event.State)
			if event.State == ReceiveSessionDone {
				break
			}
		}
		if !containsOrdered(states, []ReceiveState{ReceiveFileStarted, ReceiveFileProgress, ReceiveFileDone, ReceiveSessionDone}) {
			t.Fatalf("event order = %v", states)
		}

		sessions := service.Sessions()
		if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 {
			t.Fatalf("sessions = %#v", sessions)
		}
		file := sessions[0].Files[0]
		if file.State != ReceiveFileStateDone || file.Bytes != int64(len(content)) || file.Path != filepath.Join(dir, "events.txt") {
			t.Fatalf("file snapshot = %#v", file)
		}
	})

	t.Run("failure", func(t *testing.T) {
		service, mux, dir := newTestService(t, Config{Accept: true})
		events := service.ReceiveEvents()
		files := map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "bad.txt", Size: 3, SHA256: checksum([]byte("abc"))},
		}
		prepared := prepareFiles(t, mux, "sender", files)
		_ = waitReceiveState(t, events, ReceiveAccepted)
		if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("abd"), testSenderIP); response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("upload status = %d, want 422", response.Code)
		}
		failed := waitReceiveState(t, events, ReceiveFailed)
		if failed.FileID != "file" || failed.FileName != "bad.txt" || failed.Err == nil {
			t.Fatalf("failed event = %#v", failed)
		}
		_ = waitReceiveState(t, events, ReceiveSessionDone)
		if _, err := os.Stat(filepath.Join(dir, "bad.txt")); !os.IsNotExist(err) {
			t.Fatalf("failed file was published: %v", err)
		}
		sessions := service.Sessions()
		if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 {
			t.Fatalf("sessions = %#v", sessions)
		}
		if file := sessions[0].Files[0]; file.State != ReceiveFileStateFailed || file.Err == nil {
			t.Fatalf("file snapshot = %#v", file)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		service, mux, _ := newTestService(t, Config{Accept: true})
		events := service.ReceiveEvents()
		prepared := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
		_ = waitReceiveState(t, events, ReceiveAccepted)
		if response := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+url.QueryEscape(prepared.SessionID), nil, testSenderIP); response.Code != http.StatusOK {
			t.Fatalf("cancel status = %d", response.Code)
		}
		event := waitReceiveState(t, events, ReceiveCancelled)
		if event.SessionID != prepared.SessionID || event.Err == nil {
			t.Fatalf("cancel event = %#v", event)
		}
		if sessions := service.Sessions(); len(sessions) != 0 {
			t.Fatalf("cancelled session remains: %#v", sessions)
		}
	})
}

func TestCancelDuringUploadDiscardsFile(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	prepared := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "blocked.txt", Size: 1},
	})
	_ = waitReceiveState(t, events, ReceiveAccepted)

	body := newBlockingBody()
	defer body.releaseBody()
	query := url.Values{}
	query.Set("sessionId", prepared.SessionID)
	query.Set("fileId", "file")
	query.Set("token", prepared.Files["file"])
	request := httptest.NewRequest(http.MethodPost, v2.UploadPath+"?"+query.Encode(), body)
	request.RemoteAddr = testSenderIP
	recorder := httptest.NewRecorder()
	uploadDone := make(chan struct{})
	go func() {
		mux.ServeHTTP(recorder, request)
		close(uploadDone)
	}()

	_ = waitReceiveState(t, events, ReceiveFileStarted)
	if response := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+url.QueryEscape(prepared.SessionID), nil, testSenderIP); response.Code != http.StatusOK {
		t.Fatalf("cancel status = %d", response.Code)
	}
	_ = waitReceiveState(t, events, ReceiveCancelled)
	body.releaseBody()
	select {
	case <-uploadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("upload did not finish after cancel")
	}

	for {
		select {
		case event := <-events:
			if event.SessionID == prepared.SessionID && (event.State == ReceiveFileProgress || event.State == ReceiveFileDone || event.State == ReceiveFailed) {
				t.Fatalf("file event after cancellation: %#v", event)
			}
		case <-time.After(100 * time.Millisecond):
			if sessions := service.Sessions(); len(sessions) != 0 {
				t.Fatalf("cancelled session remains: %#v", sessions)
			}
			if _, err := os.Stat(filepath.Join(dir, "blocked.txt")); !os.IsNotExist(err) {
				t.Fatalf("cancelled file was published: %v", err)
			}
			assertNoTempFiles(t, dir)
			return
		}
	}
}

type blockingBody struct {
	once    sync.Once
	release chan struct{}
}

func newBlockingBody() *blockingBody {
	return &blockingBody{release: make(chan struct{})}
}

func (b *blockingBody) Read([]byte) (int, error) {
	<-b.release
	return 0, io.EOF
}

func (b *blockingBody) Close() error { return nil }

func (b *blockingBody) releaseBody() {
	b.once.Do(func() { close(b.release) })
}

func newTestService(t testing.TB, cfg Config) (*Service, *http.ServeMux, string) {
	t.Helper()
	if cfg.ReceiveDir == "" {
		cfg.ReceiveDir = t.TempDir()
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1}))
	}
	service, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	mux := http.NewServeMux()
	service.RegisterRoutes(mux)
	return service, mux, cfg.ReceiveDir
}

func prepareInfo(fingerprint string) v2.DeviceInfo {
	return v2.DeviceInfo{
		Alias:       "sender",
		Version:     v2.Version,
		DeviceType:  v2.DeviceHeadless,
		Fingerprint: fingerprint,
		Port:        53317,
		Protocol:    v2.ProtocolHTTP,
	}
}

func marshalPrepare(t *testing.T, fingerprint string, files map[string]v2.FileMetadata) []byte {
	t.Helper()
	return marshalPrepareWithInfo(t, prepareInfo(fingerprint), files)
}

func marshalPrepareWithInfo(t *testing.T, info v2.DeviceInfo, files map[string]v2.FileMetadata) []byte {
	t.Helper()
	body, err := json.Marshal(v2.PrepareUploadRequest{Info: info, Files: files})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func prepareFiles(t *testing.T, mux *http.ServeMux, fingerprint string, files map[string]v2.FileMetadata) v2.PrepareUploadResponse {
	t.Helper()
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, fingerprint, files), testSenderIP)
	if response.Code != http.StatusOK {
		t.Fatalf("prepare status = %d; body: %s", response.Code, response.Body.String())
	}
	var prepared v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&prepared); err != nil {
		t.Fatal(err)
	}
	if prepared.SessionID == "" {
		t.Fatal("prepare response has no session id")
	}
	return prepared
}

func doRequest(mux *http.ServeMux, method, target string, body []byte, remote string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	request.RemoteAddr = remote
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func uploadFile(t *testing.T, mux *http.ServeMux, sessionID, fileID, token string, content []byte, remote string) *httptest.ResponseRecorder {
	t.Helper()
	query := url.Values{}
	query.Set("sessionId", sessionID)
	query.Set("fileId", fileID)
	query.Set("token", token)
	return doRequest(mux, http.MethodPost, v2.UploadPath+"?"+query.Encode(), content, remote)
}

func singleFile(name string, size uint64) map[string]v2.FileMetadata {
	return map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: name, Size: size},
	}
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".part") {
			t.Errorf("temporary file %q was not removed", entry.Name())
		}
	}
}

func waitReceiveState(t *testing.T, events <-chan ReceiveEvent, state ReceiveState) ReceiveEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatalf("receive event channel closed while waiting for %s", state)
			}
			if event.State == state {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for receive state %s", state)
			return ReceiveEvent{}
		}
	}
}

func waitReceiveEvent(t *testing.T, events <-chan ReceiveEvent) ReceiveEvent {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("receive event channel closed")
		}
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for receive event")
		return ReceiveEvent{}
	}
}

func containsOrdered(states, want []ReceiveState) bool {
	index := 0
	for _, state := range states {
		if index < len(want) && state == want[index] {
			index++
		}
	}
	return index == len(want)
}
