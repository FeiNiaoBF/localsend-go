package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

func TestOfferAccept(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: time.Second})
	events := service.ReceiveEvents()
	content := []byte("offer accept")
	pending := startPrepare(t, mux, map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "offer.txt", Size: uint64(len(content))},
	}, nil)

	offered := waitReceiveState(t, events, ReceiveOffered)
	if offered.SessionID == "" || offered.SenderAlias != "sender" {
		t.Fatalf("offered event = %#v", offered)
	}
	sessions := service.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveOffered || len(sessions[0].Files) != 1 {
		t.Fatalf("offered sessions = %#v", sessions)
	}
	if _, err := os.Stat(filepath.Join(dir, "offer.txt")); !os.IsNotExist(err) {
		t.Fatalf("file appeared before acceptance: %v", err)
	}

	if err := service.AcceptSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := service.AcceptSession(offered.SessionID); err == nil {
		t.Fatal("second accept succeeded")
	}
	waitPrepared(t, pending)
	prepared := decodePrepared(t, pending)
	if prepared.SessionID != offered.SessionID || prepared.Files["file"] == "" {
		t.Fatalf("prepared = %#v", prepared)
	}
	if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP); response.Code != http.StatusOK {
		t.Fatalf("upload status = %d", response.Code)
	}
	got, err := os.ReadFile(filepath.Join(dir, "offer.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
}

func TestOfferRejectAndCommandErrors(t *testing.T) {
	t.Run("reject", func(t *testing.T) {
		service, mux, dir := newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: time.Second})
		events := service.ReceiveEvents()
		pending := startPrepare(t, mux, singleFile("reject.txt", 1), nil)
		offered := waitReceiveState(t, events, ReceiveOffered)
		if err := service.RejectSession(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		waitPrepared(t, pending)
		if pending.response.Code != http.StatusForbidden {
			t.Fatalf("prepare status = %d, want 403", pending.response.Code)
		}
		if event := waitReceiveState(t, events, ReceiveRejected); event.SessionID != offered.SessionID {
			t.Fatalf("rejected event = %#v", event)
		}
		if sessions := service.Sessions(); len(sessions) != 0 {
			t.Fatalf("rejected session remains: %#v", sessions)
		}
		if _, err := os.Stat(filepath.Join(dir, "reject.txt")); !os.IsNotExist(err) {
			t.Fatalf("rejected file exists: %v", err)
		}
	})

	t.Run("command errors", func(t *testing.T) {
		service, mux, _ := newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: time.Second})
		events := service.ReceiveEvents()
		pending := startPrepare(t, mux, singleFile("errors.txt", 1), nil)
		offered := waitReceiveState(t, events, ReceiveOffered)

		if err := service.AcceptSession("missing"); !errors.Is(err, ErrOfferNotFound) {
			t.Fatalf("accept missing = %v, want ErrOfferNotFound", err)
		}
		if err := service.RejectSession("missing"); !errors.Is(err, ErrOfferNotFound) {
			t.Fatalf("reject missing = %v, want ErrOfferNotFound", err)
		}
		if err := service.CancelSession("missing"); !errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("cancel missing = %v, want ErrSessionNotFound", err)
		}
		if err := service.CancelSession(offered.SessionID); !errors.Is(err, ErrSessionNotActive) {
			t.Fatalf("cancel offered = %v, want ErrSessionNotActive", err)
		}
		if err := service.AcceptSession(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		waitPrepared(t, pending)
		if err := service.AcceptSession(offered.SessionID); !errors.Is(err, ErrOfferNotPending) {
			t.Fatalf("repeat accept = %v, want ErrOfferNotPending", err)
		}
		if err := service.RejectSession(offered.SessionID); !errors.Is(err, ErrOfferNotPending) {
			t.Fatalf("reject accepted = %v, want ErrOfferNotPending", err)
		}
	})
}

func TestOfferTimeoutAbortAndClose(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		abort   bool
		close   bool
	}{
		{name: "timeout", timeout: 20 * time.Millisecond},
		{name: "sender abort", timeout: time.Second, abort: true},
		{name: "service close", timeout: time.Second, close: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, mux, dir := newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: test.timeout})
			events := service.ReceiveEvents()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pending := startPrepare(t, mux, singleFile("ended.txt", 1), ctx)
			offered := waitReceiveState(t, events, ReceiveOffered)
			switch {
			case test.abort:
				cancel()
			case test.close:
				service.Close()
			}
			waitPrepared(t, pending)
			if pending.response.Code != http.StatusForbidden {
				t.Fatalf("prepare status = %d, want 403", pending.response.Code)
			}
			if event := waitReceiveState(t, events, ReceiveCancelled); event.SessionID != offered.SessionID {
				t.Fatalf("cancelled event = %#v", event)
			}
			if sessions := service.Sessions(); len(sessions) != 0 {
				t.Fatalf("ended session remains: %#v", sessions)
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func TestOfferCancelAcceptedSession(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: time.Second})
	events := service.ReceiveEvents()
	pending := startPrepare(t, mux, singleFile("cancel.txt", 1), nil)
	offered := waitReceiveState(t, events, ReceiveOffered)
	if err := service.AcceptSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	prepared := decodePreparedAfter(t, pending)
	if err := service.CancelSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = waitReceiveState(t, events, ReceiveCancelled)
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("cancelled session remains: %#v", sessions)
	}
	if response := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], []byte("x"), testSenderIP); response.Code != http.StatusForbidden {
		t.Fatalf("upload after cancel = %d, want 403", response.Code)
	}
}

type pendingPrepare struct {
	response *httptest.ResponseRecorder
	done     chan struct{}
}

func startPrepare(t *testing.T, mux *http.ServeMux, files map[string]v2.FileMetadata, ctx context.Context) *pendingPrepare {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, v2.PrepareUploadPath, bytes.NewReader(marshalPrepare(t, "sender", files)))
	request.RemoteAddr = testSenderIP
	if ctx != nil {
		request = request.WithContext(ctx)
	}
	pending := &pendingPrepare{response: httptest.NewRecorder(), done: make(chan struct{})}
	go func() {
		mux.ServeHTTP(pending.response, request)
		close(pending.done)
	}()
	return pending
}

func waitPrepared(t *testing.T, pending *pendingPrepare) {
	t.Helper()
	select {
	case <-pending.done:
	case <-time.After(3 * time.Second):
		t.Fatal("prepare-upload did not finish")
	}
}

func decodePrepared(t *testing.T, pending *pendingPrepare) v2.PrepareUploadResponse {
	t.Helper()
	if pending.response.Code != http.StatusOK {
		t.Fatalf("prepare status = %d; body: %s", pending.response.Code, pending.response.Body.String())
	}
	var response v2.PrepareUploadResponse
	if err := json.NewDecoder(pending.response.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	return response
}

func decodePreparedAfter(t *testing.T, pending *pendingPrepare) v2.PrepareUploadResponse {
	t.Helper()
	waitPrepared(t, pending)
	return decodePrepared(t, pending)
}
