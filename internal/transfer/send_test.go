package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func TestSendFiles(t *testing.T) {
	sender := newTestSender(t)
	paths := []string{
		writeTestFile(t, "hello.txt", []byte("hello")),
		writeTestFile(t, "large.bin", bytes.Repeat([]byte{0x42}, 2<<20)),
		writeTestFile(t, "empty.txt", nil),
	}

	var mu sync.Mutex
	uploaded := make(map[string][]byte)
	contentLengths := make(map[string]int64)
	cancelled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			request := decodePrepareRequest(t, r)
			if request.Info.Fingerprint != sender.info.Fingerprint {
				t.Errorf("sender fingerprint = %q, want %q", request.Info.Fingerprint, sender.info.Fingerprint)
			}
			writePrepareResponse(t, w, "session", allTokens(request))
		case v2.UploadPath:
			fileID := r.URL.Query().Get("fileId")
			if r.URL.Query().Get("token") != "token-"+fileID {
				t.Errorf("token = %q", r.URL.Query().Get("token"))
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read upload: %v", err)
			}
			mu.Lock()
			uploaded[fileID] = body
			contentLengths[fileID] = r.ContentLength
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			mu.Lock()
			cancelled = true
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
		t.Fatalf("result = %#v", result)
	}
	if len(result.Files) != len(paths) {
		t.Fatalf("files = %d, want %d", len(result.Files), len(paths))
	}
	for index, path := range paths {
		if !result.Files[index].Uploaded {
			t.Errorf("file %d was not uploaded", index)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fileID := result.Files[index].ID
		mu.Lock()
		if !bytes.Equal(uploaded[fileID], content) {
			t.Errorf("uploaded content for file %d differs", index)
		}
		if contentLengths[fileID] != int64(len(content)) {
			t.Errorf("Content-Length for file %d = %d, want %d", index, contentLengths[fileID], len(content))
		}
		mu.Unlock()
	}
	mu.Lock()
	if cancelled {
		t.Fatal("cancel was called after a successful send")
	}
	mu.Unlock()
	if last := events[len(events)-1]; last.State != SendCompleted {
		t.Errorf("last event = %#v, want completed", last)
	}
	if done := countState(events, SendFileDone); done != len(paths) {
		t.Errorf("file-done events = %d, want %d", done, len(paths))
	}
}

func TestSendPrepareNoContent(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "empty.txt", nil)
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

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionID != "" || len(result.Files) != 0 {
		t.Fatalf("result = %#v, want no session or files", result)
	}
}

func TestSendPrepareStatusErrors(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "file.txt", []byte("x"))
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == v2.InfoPath {
					w.WriteHeader(http.StatusOK)
					return
				}
				http.Error(w, "rejected", status)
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

func TestSendUploadFailureKeepsCompletedFiles(t *testing.T) {
	sender := newTestSender(t)
	paths := []string{
		writeTestFile(t, "a.txt", []byte("a")),
		writeTestFile(t, "b.txt", []byte("b")),
	}
	var uploads atomic.Int32
	var cancelled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			writePrepareResponse(t, w, "session", allTokens(decodePrepareRequest(t, r)))
		case v2.UploadPath:
			if uploads.Add(1) == 2 {
				http.Error(w, "bad file", http.StatusUnprocessableEntity)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			cancelled.Store(true)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), paths, nil)
	if err == nil {
		t.Fatal("expected an upload error")
	}
	if !cancelled.Load() {
		t.Fatal("cancel was not called")
	}
	if len(result.Files) != 2 || !result.Files[0].Uploaded || result.Files[1].Uploaded || result.Files[1].Err == nil {
		t.Fatalf("result files = %#v", result.Files)
	}
	var statusErr *StatusError
	if !errors.As(result.Files[1].Err, &statusErr) || statusErr.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("second file error = %v, want 422 StatusError", result.Files[1].Err)
	}
}

func TestSendPartialTokensCancelsWithoutUpload(t *testing.T) {
	sender := newTestSender(t)
	paths := []string{
		writeTestFile(t, "a.txt", []byte("a")),
		writeTestFile(t, "b.txt", []byte("b")),
	}
	var uploadCalled atomic.Bool
	var cancelCalled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			request := decodePrepareRequest(t, r)
			var first string
			for id := range request.Files {
				first = id
				break
			}
			writePrepareResponse(t, w, "session", map[string]string{first: "token"})
		case v2.UploadPath:
			uploadCalled.Store(true)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			cancelCalled.Store(true)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := sender.Send(context.Background(), targetForServer(t, server.URL, v2.ProtocolHTTP, ""), paths, nil)
	if err == nil {
		t.Fatal("expected partial acceptance error")
	}
	if len(result.Files) != len(paths) {
		t.Fatalf("result files = %d, want %d", len(result.Files), len(paths))
	}
	if uploadCalled.Load() {
		t.Fatal("upload was called despite partial acceptance")
	}
	if !cancelCalled.Load() {
		t.Fatal("cancel was not called")
	}
}

func TestSendPreflightFallsBackToNextAddress(t *testing.T) {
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

func TestSendPinnedHTTPS(t *testing.T) {
	receiverIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var prepares atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			prepares.Add(1)
			writePrepareResponse(t, w, "session", allTokens(decodePrepareRequest(t, r)))
		case v2.UploadPath:
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			w.WriteHeader(http.StatusOK)
		}
	}))
	server.TLS = security.ServerTLSConfig(receiverIdentity)
	server.StartTLS()
	defer server.Close()

	sender := newTestSender(t)
	path := writeTestFile(t, "pinned.txt", []byte("pinned"))
	fingerprint := security.Fingerprint(server.Certificate().Raw)

	wrong := targetForServer(t, server.URL, v2.ProtocolHTTPS, strings.Repeat("0", 64))
	if _, err := sender.Send(context.Background(), wrong, []string{path}, nil); err == nil {
		t.Fatal("send with a wrong fingerprint succeeded")
	}
	if prepares.Load() != 0 {
		t.Fatalf("prepare-upload was called %d times before pinning failed", prepares.Load())
	}

	target := targetForServer(t, server.URL, v2.ProtocolHTTPS, fingerprint)
	result, err := sender.Send(context.Background(), target, []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || !result.Files[0].Uploaded {
		t.Fatalf("result = %#v", result)
	}
}

func TestSendCancelDuringUpload(t *testing.T) {
	sender := newTestSender(t)
	path := writeTestFile(t, "large.bin", bytes.Repeat([]byte{0x5a}, 1<<20))
	uploadStarted := make(chan struct{})
	release := make(chan struct{})
	var cancelCalled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			writePrepareResponse(t, w, "session", allTokens(decodePrepareRequest(t, r)))
		case v2.UploadPath:
			close(uploadStarted)
			<-release
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			cancelCalled.Store(true)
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
	if !cancelCalled.Load() {
		t.Fatal("cancel was not called")
	}
}

func TestTargetValidate(t *testing.T) {
	httpsAddress := Address{Protocol: v2.ProtocolHTTPS, IP: netip.MustParseAddr("192.168.1.20"), Port: 53317}
	httpAddress := Address{Protocol: v2.ProtocolHTTP, IP: netip.MustParseAddr("192.168.1.20"), Port: 53317}
	tests := []struct {
		name    string
		target  Target
		wantErr bool
	}{
		{name: "http address", target: Target{Addresses: []Address{httpAddress}}},
		{name: "pinned https address", target: Target{Fingerprint: "AA", Addresses: []Address{httpsAddress}}},
		{name: "no address", target: Target{}, wantErr: true},
		{name: "invalid address", target: Target{Addresses: []Address{{Protocol: v2.ProtocolHTTP, IP: netip.MustParseAddr("192.168.1.20")}}}, wantErr: true},
		{name: "https without fingerprint", target: Target{Addresses: []Address{httpsAddress}}, wantErr: true},
		{name: "http with fingerprint", target: Target{Fingerprint: "AA", Addresses: []Address{httpAddress}}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.target.Validate()
			if (err != nil) != test.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
	if _, err := newTestSender(t).Send(context.Background(), Target{}, nil, nil); err == nil {
		t.Fatal("Send accepted an empty file list")
	}
}

func newTestSender(tb testing.TB) *Sender {
	tb.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		tb.Fatal(err)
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
		tb.Fatal(err)
	}
	return sender
}

func writeTestFile(tb testing.TB, name string, content []byte) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		tb.Fatal(err)
	}
	return path
}

func targetForServer(tb testing.TB, rawURL string, protocol v2.Protocol, fingerprint string) Target {
	tb.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		tb.Fatal(err)
	}
	address, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		tb.Fatal(err)
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil {
		tb.Fatal(err)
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

func successfulReceiver(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			writePrepareResponse(t, w, "session", allTokens(decodePrepareRequest(t, r)))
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

func decodePrepareRequest(t testing.TB, r *http.Request) v2.PrepareUploadRequest {
	t.Helper()
	var request v2.PrepareUploadRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		t.Errorf("decode prepare request: %v", err)
	}
	return request
}

func allTokens(request v2.PrepareUploadRequest) map[string]string {
	tokens := make(map[string]string, len(request.Files))
	for id := range request.Files {
		tokens[id] = "token-" + id
	}
	return tokens
}

func writePrepareResponse(t testing.TB, w http.ResponseWriter, sessionID string, tokens map[string]string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: sessionID, Files: tokens}); err != nil {
		t.Errorf("encode prepare response: %v", err)
	}
}

func countState(events []SendEvent, state SendState) int {
	count := 0
	for _, event := range events {
		if event.State == state {
			count++
		}
	}
	return count
}
