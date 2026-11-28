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
		t.Fatalf("prepare status = %d, body = %s", pending.response.Code, pending.response.Body.String())
	}
	var response v2.PrepareUploadResponse
	if err := json.NewDecoder(pending.response.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	return response
}

func newAskService(t *testing.T, timeout time.Duration) (*Service, *http.ServeMux, string) {
	t.Helper()
	return newTestService(t, Config{Approval: ApprovalAsk, OfferTimeout: timeout})
}

func TestOfferAcceptReturnsTokensAndUploads(t *testing.T) {
	service, mux, dir := newAskService(t, time.Second)
	events := service.ReceiveEvents()
	content := []byte("offer accept")
	pending := startPrepare(t, mux, map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "offer.txt", Size: uint64(len(content))},
	}, nil)

	offered := waitReceiveState(t, events, ReceiveOffered)
	if offered.SessionID == "" || offered.SenderAlias != "sender" {
		t.Fatalf("unexpected offered event: %#v", offered)
	}
	if sessions := service.Sessions(); len(sessions) != 1 || sessions[0].State != ReceiveOffered || len(sessions[0].Files) != 1 {
		t.Fatalf("unexpected offered snapshot: %#v", sessions)
	}
	assertNoTempFiles(t, dir)
	if _, err := os.Stat(filepath.Join(dir, "offer.txt")); !os.IsNotExist(err) {
		t.Fatalf("file appeared before acceptance: %v", err)
	}

	if err := service.AcceptSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	waitPrepared(t, pending)
	prepared := decodePrepared(t, pending)
	if prepared.SessionID != offered.SessionID || prepared.Files["file"] == "" {
		t.Fatalf("unexpected prepared response: %#v", prepared)
	}
	upload := uploadFile(t, mux, prepared.SessionID, "file", prepared.Files["file"], content, testSenderIP)
	if upload.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", upload.Code, upload.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "offer.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, content) {
		t.Fatalf("content = %q, want %q", data, content)
	}
}

func TestOfferRejectReturns403AndNoFile(t *testing.T) {
	service, mux, dir := newAskService(t, time.Second)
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
	if _, ok := waitReceiveOptional(t, events, ReceiveRejected); !ok {
		t.Fatal("no rejected event")
	}
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("rejected session remains: %#v", sessions)
	}
	assertNoTempFiles(t, dir)
}

func TestOfferTimeoutReturns403AndRemovesSession(t *testing.T) {
	service, mux, dir := newAskService(t, 20*time.Millisecond)
	events := service.ReceiveEvents()
	pending := startPrepare(t, mux, singleFile("timeout.txt", 1), nil)
	_ = waitReceiveState(t, events, ReceiveOffered)
	waitPrepared(t, pending)
	if pending.response.Code != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", pending.response.Code)
	}
	if _, ok := waitReceiveOptional(t, events, ReceiveCancelled); !ok {
		t.Fatal("no cancelled event for timeout")
	}
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("timed-out session remains: %#v", sessions)
	}
	assertNoTempFiles(t, dir)
}

func TestOfferSenderAbortReturns403AndRemovesSession(t *testing.T) {
	service, mux, _ := newAskService(t, time.Second)
	events := service.ReceiveEvents()
	ctx, cancel := context.WithCancel(context.Background())
	pending := startPrepare(t, mux, singleFile("abort.txt", 1), ctx)
	_ = waitReceiveState(t, events, ReceiveOffered)
	cancel()
	waitPrepared(t, pending)
	if pending.response.Code != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", pending.response.Code)
	}
	if _, ok := waitReceiveOptional(t, events, ReceiveCancelled); !ok {
		t.Fatal("no cancelled event for sender abort")
	}
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("aborted session remains: %#v", sessions)
	}
}

func TestOfferServiceCloseWakesPrepare(t *testing.T) {
	service, mux, _ := newAskService(t, time.Second)
	events := service.ReceiveEvents()
	pending := startPrepare(t, mux, singleFile("close.txt", 1), nil)
	_ = waitReceiveState(t, events, ReceiveOffered)
	service.Close()
	waitPrepared(t, pending)
	if pending.response.Code != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", pending.response.Code)
	}
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
		case <-time.After(time.Second):
			t.Fatal("receive event channel did not close")
		}
	}
}

func TestCancelSessionAPI(t *testing.T) {
	service, mux, _ := newAskService(t, time.Second)
	events := service.ReceiveEvents()
	pending := startPrepare(t, mux, singleFile("cancel-api.txt", 1), nil)
	offered := waitReceiveState(t, events, ReceiveOffered)
	if err := service.CancelSession(offered.SessionID); !errors.Is(err, ErrSessionNotActive) {
		t.Fatalf("cancel offered error = %v, want ErrSessionNotActive", err)
	}
	if err := service.AcceptSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	waitPrepared(t, pending)
	if err := service.CancelSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = waitReceiveState(t, events, ReceiveCancelled)
	if len(service.Sessions()) != 0 {
		t.Fatalf("cancelled session remains: %#v", service.Sessions())
	}
	if err := service.CancelSession("missing"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrSessionNotFound", err)
	}
}

func TestOfferRepeatedDecisionFails(t *testing.T) {
	service, mux, _ := newAskService(t, time.Second)
	events := service.ReceiveEvents()
	pending := startPrepare(t, mux, singleFile("duplicate.txt", 1), nil)
	offered := waitReceiveState(t, events, ReceiveOffered)
	if err := service.AcceptSession(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := service.AcceptSession(offered.SessionID); err == nil {
		t.Fatal("second accept succeeded")
	}
	waitPrepared(t, pending)
	if err := service.RejectSession(offered.SessionID); err == nil {
		t.Fatal("reject after accept succeeded")
	}
}

func waitReceiveOptional(t *testing.T, events <-chan ReceiveEvent, state ReceiveState) (ReceiveEvent, bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return ReceiveEvent{}, false
			}
			if event.State == state {
				return event, true
			}
		case <-deadline:
			return ReceiveEvent{}, false
		}
	}
}
