package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func TestSenderSendsFiles(t *testing.T) {
	sender := newTestSender(t)
	paths := []string{
		writeTestFile(t, "hello.txt", []byte("hello")),
		writeTestFile(t, "large.bin", bytes.Repeat([]byte{0x42}, 2<<20)),
	}

	var mu sync.Mutex
	uploaded := make(map[string][]byte)
	contentLengths := make(map[string]int64)
	cancelCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if request.Info.Fingerprint != sender.info.Fingerprint {
				t.Errorf("sender fingerprint = %q, want %q", request.Info.Fingerprint, sender.info.Fingerprint)
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{
				SessionID: "session",
				Files:     tokens,
			})
		case v2.UploadPath:
			query := r.URL.Query()
			if query.Get("sessionId") != "session" {
				t.Errorf("session ID = %q", query.Get("sessionId"))
			}
			fileID := query.Get("fileId")
			if query.Get("token") != "token-"+fileID {
				t.Errorf("token = %q", query.Get("token"))
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read upload body: %v", err)
			}
			mu.Lock()
			uploaded[fileID] = body
			contentLengths[fileID] = r.ContentLength
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			mu.Lock()
			cancelCalled = true
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	target := targetForServer(t, server.URL, v2.ProtocolHTTP, "")
	var events []SendEvent
	result, err := sender.Send(context.Background(), target, paths, func(event SendEvent) {
		events = append(events, event)
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionID != "session" || result.Address.Port != target.Addresses[0].Port {
		t.Fatalf("unexpected result: %#v", result)
	}
	if len(result.Files) != 2 || !result.Files[0].Uploaded || !result.Files[1].Uploaded {
		t.Fatalf("unexpected files: %#v", result.Files)
	}
	mu.Lock()
	defer mu.Unlock()
	if cancelCalled {
		t.Fatal("cancel was called after a successful send")
	}
	for index, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fileID := result.Files[index].ID
		if !bytes.Equal(uploaded[fileID], content) {
			t.Errorf("uploaded file %d content mismatch", index)
		}
		if contentLengths[fileID] != int64(len(content)) {
			t.Errorf("Content-Length for file %d = %d, want %d", index, contentLengths[fileID], len(content))
		}
	}
	if last := events[len(events)-1]; last.State != SendCompleted {
		t.Errorf("last event = %#v, want completed", last)
	}
	fileDone := 0
	for _, event := range events {
		if event.State == SendFileDone {
			fileDone++
		}
	}
	if fileDone != len(paths) {
		t.Errorf("file-done events = %d, want %d", fileDone, len(paths))
	}
}

func TestSenderPrepareNoContent(t *testing.T) {
	sender := newTestSender(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	path := writeTestFile(t, "empty.txt", nil)
	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionID != "" || len(result.Files) != 0 {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestSenderPrepareStatusErrors(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "file.txt", []byte("x"))
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == v2.InfoPath {
					w.WriteHeader(http.StatusOK)
					return
				}
				w.WriteHeader(status)
			}))
			defer server.Close()

			_, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
			var statusErr *StatusError
			if !errors.As(err, &statusErr) || statusErr.StatusCode != status {
				t.Fatalf("error = %v, want StatusError %d", err, status)
			}
		})
	}
}

func TestSenderUploadErrorCancelsSession(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "file.txt", []byte("x"))
	var cancelCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: "session", Files: tokens})
		case v2.UploadPath:
			w.WriteHeader(http.StatusUnprocessableEntity)
		case v2.CancelPath:
			cancelCalled = true
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
	if err == nil {
		t.Fatal("expected upload error")
	}
	if !cancelCalled {
		t.Fatal("cancel was not called")
	}
	if len(result.Files) != 1 || result.Files[0].Err == nil || result.Files[0].Uploaded {
		t.Fatalf("unexpected result: %#v", result.Files)
	}
}

func TestSenderPartialTokensCancelsWithoutUpload(t *testing.T) {
	sender := newTestSender(t)
	paths := []string{
		writeTestFile(t, "a.txt", []byte("a")),
		writeTestFile(t, "b.txt", []byte("b")),
	}
	var uploadCalled bool
	var cancelCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var only string
			for id := range request.Files {
				only = id
				break
			}
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{
				SessionID: "session",
				Files:     map[string]string{only: "token"},
			})
		case v2.UploadPath:
			uploadCalled = true
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			cancelCalled = true
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), paths, nil)
	if err == nil {
		t.Fatal("expected partial acceptance error")
	}
	if len(result.Files) != len(paths) {
		t.Fatalf("partial result files = %d, want %d", len(result.Files), len(paths))
	}
	if uploadCalled {
		t.Fatal("upload was called despite partial acceptance")
	}
	if !cancelCalled {
		t.Fatal("cancel was not called")
	}
}

func TestSenderPreflightFallsBackToNextAddress(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "file.txt", []byte("x"))
	server := successfulReceiver(t)
	defer server.Close()

	target := targetForServer(t, server.URL, v2.ProtocolHTTP, "")
	target.Addresses = append([]Address{{
		Protocol: v2.ProtocolHTTP,
		IP:       netip.MustParseAddr("127.0.0.1"),
		Port:     1,
	}}, target.Addresses...)

	result, err := sender.Send(context.Background(), target, []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Address.Port != target.Addresses[1].Port {
		t.Errorf("address = %s, want fallback %s", result.Address, target.Addresses[1])
	}
}

func TestSenderUploadsEmptyFile(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "empty.txt", nil)
	var uploaded bool
	var contentLength int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: "session", Files: tokens})
		case v2.UploadPath:
			uploaded = true
			contentLength = r.ContentLength
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !uploaded || contentLength != 0 {
		t.Fatalf("uploaded=%t Content-Length=%d, want empty upload", uploaded, contentLength)
	}
	if len(result.Files) != 1 || !result.Files[0].Uploaded || result.Files[0].Bytes != 0 {
		t.Fatalf("unexpected result: %#v", result.Files)
	}
}

func TestSenderCancelDuringUpload(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "large.bin", bytes.Repeat([]byte{0x5a}, 1<<20))
	uploadStarted := make(chan struct{})
	release := make(chan struct{})
	var cancelCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: "session", Files: tokens})
		case v2.UploadPath:
			close(uploadStarted)
			<-release
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			cancelCalled = true
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := sender.Send(ctx, targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
		done <- err
	}()

	select {
	case <-uploadStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Send error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not return after cancellation")
	}
	if !cancelCalled {
		t.Fatal("cancel was not called")
	}
}

func successfulReceiver(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode prepare request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: "session", Files: tokens})
		case v2.UploadPath:
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func newTestSender(t *testing.T) *Sender {
	t.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	info := v2.DeviceInfo{
		Alias:       "sender",
		Version:     v2.Version,
		DeviceType:  v2.DeviceHeadless,
		Fingerprint: identity.Fingerprint(),
		Port:        53317,
		Protocol:    v2.ProtocolHTTP,
	}
	sender, err := NewSender(identity, info, slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1})))
	if err != nil {
		t.Fatal(err)
	}
	return sender
}

func writeTestFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func targetForServer(t *testing.T, rawURL string, protocol v2.Protocol, fingerprint string) Target {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	address, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		t.Fatal(err)
	}
	port, err := net.LookupPort("tcp", parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	return Target{
		Fingerprint: fingerprint,
		Addresses: []Address{{
			Protocol: protocol,
			IP:       address,
			Port:     uint16(port),
		}},
	}
}

func TestPrepareResponseHeaderTimeoutCoversPrepareWait(t *testing.T) {
	client := (&Sender{}).clientFor(Address{Protocol: v2.ProtocolHTTP}, Target{})
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if transport.ResponseHeaderTimeout <= sendPrepareTimeout {
		t.Fatalf("response header timeout %s does not cover prepare timeout %s", transport.ResponseHeaderTimeout, sendPrepareTimeout)
	}
}
