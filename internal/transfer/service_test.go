package transfer

import (
	"bytes"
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
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

const testSenderIP = "192.168.1.20:40000"

func TestPrepareAndUploadFile(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	content := []byte("hello localsend")
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file-1": {
			ID:       "file-1",
			FileName: "hello.txt",
			Size:     uint64(len(content)),
			SHA256:   checksum(content),
		},
	})

	uploadResponse := uploadFile(t, mux, response.SessionID, "file-1", response.Files["file-1"], content, testSenderIP)
	if uploadResponse.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200; body: %s", uploadResponse.Code, uploadResponse.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, content) {
		t.Errorf("received content = %q, want %q", data, content)
	}
	assertNoTempFiles(t, dir)
}

func TestPrepareRejectsWhenNotAccepting(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: false})
	body := marshalPrepare(t, "sender", map[string]v2.FileMetadata{})
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, body, testSenderIP)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}

func TestPrepareEmptyFileListReturnsNoContent(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	body := marshalPrepare(t, "sender", map[string]v2.FileMetadata{})
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, body, testSenderIP)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
}

func TestPrepareRejectsTooManyFiles(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true, MaxFiles: 1})
	files := map[string]v2.FileMetadata{
		"a": {ID: "a", FileName: "a.txt", Size: 1},
		"b": {ID: "b", FileName: "b.txt", Size: 1},
	}
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestPrepareRejectsTooLargeSession(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true, MaxTotalBytes: 10})
	files := map[string]v2.FileMetadata{
		"a": {ID: "a", FileName: "a.txt", Size: 11},
	}
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestPrepareRejectsSecondSessionFromSameSender(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	files := map[string]v2.FileMetadata{"a": {ID: "a", FileName: "a.txt", Size: 1}}
	first := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}
	second := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
	if second.Code != http.StatusConflict {
		t.Fatalf("second status = %d, want 409", second.Code)
	}
}

func TestPrepareRejectsTooManySessions(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true, MaxSessions: 1})
	files := map[string]v2.FileMetadata{"a": {ID: "a", FileName: "a.txt", Size: 1}}
	first := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "one", files), testSenderIP)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}
	second := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "two", files), testSenderIP)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", second.Code)
	}
}

func TestUploadRejectsWrongToken(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	upload := uploadFile(t, mux, response.SessionID, "file", "wrong-token", []byte("x"), testSenderIP)
	if upload.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", upload.Code)
	}
	assertNoTempFiles(t, dir)
}

func TestUploadRejectsDifferentIP(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], []byte("x"), "192.168.1.99:40000")
	if upload.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", upload.Code)
	}
}

func TestUploadRejectsChecksumMismatch(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "file.txt", Size: 3, SHA256: checksum([]byte("abc"))},
	})
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], []byte("abd"), testSenderIP)
	if upload.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", upload.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "file.txt")); !os.IsNotExist(err) {
		t.Fatalf("file was published despite checksum mismatch: %v", err)
	}
	assertNoTempFiles(t, dir)
}

func TestUploadRejectsSizeMismatch(t *testing.T) {
	tests := []struct {
		name string
		body []byte
	}{
		{name: "short", body: []byte("ab")},
		{name: "long", body: []byte("abcd")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, mux, dir := newTestService(t, Config{Accept: true})
			response := prepareFiles(t, mux, "sender", singleFile("file.txt", 3))
			upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], test.body, testSenderIP)
			if upload.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", upload.Code)
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func TestUploadRejectsDuplicate(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	content := []byte("abc")
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "file.txt", Size: 3, SHA256: checksum(content)},
	})
	first := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], content, testSenderIP)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}
	second := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], content, testSenderIP)
	if second.Code != http.StatusConflict {
		t.Fatalf("second status = %d, want 409", second.Code)
	}
}

func TestUploadEmptyFile(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "empty.txt", Size: 0, SHA256: checksum(nil)},
	})
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], nil, testSenderIP)
	if upload.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", upload.Code)
	}
	info, err := os.Stat(filepath.Join(dir, "empty.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("size = %d, want 0", info.Size())
	}
}

func TestUploadLargeFile(t *testing.T) {
	_, mux, dir := newTestService(t, Config{Accept: true})
	content := bytes.Repeat([]byte("0123456789"), 200000) // 2 MiB
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "large.bin", Size: uint64(len(content)), SHA256: checksum(content)},
	})
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], content, testSenderIP)
	if upload.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", upload.Code)
	}
	got, err := os.ReadFile(filepath.Join(dir, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("large file content differs")
	}
}

func TestCancelRemovesSession(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	cancel := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+url.QueryEscape(response.SessionID), nil, testSenderIP)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200", cancel.Code)
	}
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], []byte("x"), testSenderIP)
	if upload.Code != http.StatusForbidden {
		t.Fatalf("upload after cancel = %d, want 403", upload.Code)
	}
}

func TestPrepareRejectsPathTraversal(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	files := map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "../evil", Size: 1},
	}
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, "sender", files), testSenderIP)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestCancelRemovesTemporaryFile(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Accept: true})
	response := prepareFiles(t, mux, "sender", singleFile("file.txt", 1))
	sess := service.session(response.SessionID)
	if sess == nil {
		t.Fatal("session not found")
	}
	temp, err := os.CreateTemp(dir, ".localsend-*.part")
	if err != nil {
		t.Fatal(err)
	}
	tempPath := temp.Name()
	if err := temp.Close(); err != nil {
		t.Fatal(err)
	}
	sess.setTemp("file", tempPath)

	cancel := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+url.QueryEscape(response.SessionID), nil, testSenderIP)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200", cancel.Code)
	}
	if _, err := os.Stat(tempPath); !os.IsNotExist(err) {
		t.Fatalf("temporary file still exists: %v", err)
	}
}

func TestCancelUnknownSessionIsOK(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	response := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId=missing", nil, testSenderIP)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
}

func TestSessionExpiry(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Accept: true, SessionTTL: time.Millisecond})
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	service.expire(time.Now().Add(time.Minute))
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], []byte("x"), testSenderIP)
	if upload.Code != http.StatusForbidden {
		t.Fatalf("upload after expiry = %d, want 403", upload.Code)
	}
}

func TestUploadRejectsMissingParameters(t *testing.T) {
	_, mux, _ := newTestService(t, Config{Accept: true})
	response := doRequest(mux, http.MethodPost, v2.UploadPath, nil, testSenderIP)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestUniqueDestinationAddsSuffix(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(first, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := uniqueDestination(dir, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "a (1).txt") {
		t.Fatalf("destination = %q, want a (1).txt", got)
	}
}

func newTestService(t *testing.T, cfg Config) (*Service, *http.ServeMux, string) {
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

func prepareFiles(t *testing.T, mux *http.ServeMux, fingerprint string, files map[string]v2.FileMetadata) v2.PrepareUploadResponse {
	t.Helper()
	response := doRequest(mux, http.MethodPost, v2.PrepareUploadPath, marshalPrepare(t, fingerprint, files), testSenderIP)
	if response.Code != http.StatusOK {
		t.Fatalf("prepare status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	var decoded v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SessionID == "" {
		t.Fatal("prepare response has no session id")
	}
	return decoded
}

func marshalPrepare(t *testing.T, fingerprint string, files map[string]v2.FileMetadata) []byte {
	t.Helper()
	request := v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: fingerprint,
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: files,
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return body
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
