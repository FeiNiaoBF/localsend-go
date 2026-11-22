package transfer

import (
	"bytes"
	"errors"
	"io"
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
)

func TestReceiveEventsAndSnapshot(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	content := bytes.Repeat([]byte("0123456789"), 200000) // 2 MiB
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "large.bin", Size: uint64(len(content)), SHA256: checksum(content)},
	})

	accepted := waitReceiveState(t, events, ReceiveAccepted)
	if accepted.SessionID != response.SessionID || accepted.SenderAlias != "sender" || accepted.SenderFingerprint != "sender" {
		t.Fatalf("unexpected accepted event: %#v", accepted)
	}

	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], content, testSenderIP)
	if upload.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", upload.Code, upload.Body.String())
	}

	var states []ReceiveState
	for {
		event := waitReceiveEvent(t, events)
		states = append(states, event.State)
		if event.State == ReceiveSessionDone {
			break
		}
	}
	order := []ReceiveState{ReceiveFileStarted, ReceiveFileProgress, ReceiveFileDone, ReceiveSessionDone}
	if !containsOrdered(states, order) {
		t.Fatalf("event states = %v, want ordered %v", states, order)
	}
	if !bytes.Equal(mustReadFile(t, filepath.Join(dir, "large.bin")), content) {
		t.Fatal("received content differs")
	}

	sessions := service.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	session := sessions[0]
	if session.ID != response.SessionID || session.State != ReceiveSessionDone {
		t.Fatalf("unexpected session snapshot: %#v", session)
	}
	if len(session.Files) != 1 || session.Files[0].State != ReceiveFileStateDone || session.Files[0].Bytes != int64(len(content)) {
		t.Fatalf("unexpected file snapshot: %#v", session.Files)
	}
	if session.Files[0].Path != filepath.Join(dir, "large.bin") {
		t.Fatalf("snapshot path = %q", session.Files[0].Path)
	}
}

func TestReceiveEventsFailureAndSnapshot(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "bad.txt", Size: 3, SHA256: checksum([]byte("abc"))},
	})
	_ = waitReceiveState(t, events, ReceiveAccepted)
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], []byte("abd"), testSenderIP)
	if upload.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload status = %d, want 422", upload.Code)
	}

	failed := waitReceiveState(t, events, ReceiveFailed)
	if failed.FileID != "file" || failed.FileName != "bad.txt" || failed.Err == nil {
		t.Fatalf("unexpected failure event: %#v", failed)
	}
	_ = waitReceiveState(t, events, ReceiveSessionDone)
	if _, err := os.Stat(filepath.Join(dir, "bad.txt")); !os.IsNotExist(err) {
		t.Fatalf("failed file was published: %v", err)
	}
	sessions := service.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 {
		t.Fatalf("unexpected sessions: %#v", sessions)
	}
	if sessions[0].Files[0].State != ReceiveFileStateFailed || sessions[0].Files[0].Err == nil {
		t.Fatalf("unexpected failed file snapshot: %#v", sessions[0].Files[0])
	}
}

func TestReceiveEventsCancelAndSnapshot(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	_ = waitReceiveState(t, events, ReceiveAccepted)
	cancel := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+response.SessionID, nil, testSenderIP)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d", cancel.Code)
	}
	event := waitReceiveState(t, events, ReceiveCancelled)
	if event.SessionID != response.SessionID || event.Err == nil {
		t.Fatalf("unexpected cancel event: %#v", event)
	}
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("cancelled session remains in snapshot: %#v", sessions)
	}
}

func TestReceiveEventsExpiryAndSnapshot(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Accept: true, SessionTTL: time.Millisecond})
	events := service.ReceiveEvents()
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	_ = waitReceiveState(t, events, ReceiveAccepted)
	service.expire(time.Now().Add(time.Second))
	event := waitReceiveState(t, events, ReceiveCancelled)
	if event.SessionID != response.SessionID {
		t.Fatalf("unexpected expiry event: %#v", event)
	}
	if sessions := service.Sessions(); len(sessions) != 0 {
		t.Fatalf("expired session remains in snapshot: %#v", sessions)
	}
}

func TestReceiveEventsCloseEmitsCancelledAndCloses(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	response := prepareFiles(t, mux, "sender", singleFile("a.txt", 1))
	_ = waitReceiveState(t, events, ReceiveAccepted)
	service.Close()
	event := waitReceiveState(t, events, ReceiveCancelled)
	if event.SessionID != response.SessionID {
		t.Fatalf("unexpected close event: %#v", event)
	}
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("receive event channel remained open after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("receive event channel did not close")
	}
}

func TestSessionCancelWinsBeforeCompletion(t *testing.T) {
	sess, err := newSession(netip.MustParseAddr("192.168.1.20"), "fp", "fp", "sender", singleFile("a.txt", 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.accept(); err != nil {
		t.Fatal(err)
	}
	if _, ok := sess.beginUpload("file"); !ok {
		t.Fatal("beginUpload failed")
	}
	if !sess.cancelSession(errors.New("cancel")) {
		t.Fatal("cancelSession did not win")
	}
	if sess.setProgress("file", 1) {
		t.Fatal("progress updated after cancel")
	}
	if sess.fail("file", errors.New("fail")) {
		t.Fatal("failure updated after cancel")
	}
	if sess.complete("file", "final", 1) {
		t.Fatal("completion updated after cancel")
	}
	remaining, done := sess.endUpload()
	if remaining != 1 || done {
		t.Fatalf("endUpload = (%d, %t), want (1, false)", remaining, done)
	}
}

func TestSessionCompletionWinsBeforeLateCancel(t *testing.T) {
	sess, err := newSession(netip.MustParseAddr("192.168.1.20"), "fp", "fp", "sender", singleFile("a.txt", 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.accept(); err != nil {
		t.Fatal(err)
	}
	if _, ok := sess.beginUpload("file"); !ok {
		t.Fatal("beginUpload failed")
	}
	if !sess.complete("file", "final", 1) {
		t.Fatal("complete failed")
	}
	if sess.cancelSession(errors.New("late cancel")) {
		t.Fatal("late cancel won after completion")
	}
	remaining, done := sess.endUpload()
	if remaining != 0 || !done {
		t.Fatalf("endUpload = (%d, %t), want (0, true)", remaining, done)
	}
}

func TestCancelDuringUploadDoesNotEmitFileTerminal(t *testing.T) {
	service, mux, dir := newTestService(t, Config{Accept: true})
	events := service.ReceiveEvents()
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "blocked.txt", Size: 1},
	})
	_ = waitReceiveState(t, events, ReceiveAccepted)

	body := newBlockingReadCloser()
	query := url.Values{}
	query.Set("sessionId", response.SessionID)
	query.Set("fileId", "file")
	query.Set("token", response.Files["file"])
	request := httptest.NewRequest(http.MethodPost, v2.UploadPath+"?"+query.Encode(), body)
	request.RemoteAddr = testSenderIP
	recorder := httptest.NewRecorder()
	uploadDone := make(chan struct{})
	go func() {
		mux.ServeHTTP(recorder, request)
		close(uploadDone)
	}()

	_ = waitReceiveState(t, events, ReceiveFileStarted)
	cancel := doRequest(mux, http.MethodPost, v2.CancelPath+"?sessionId="+response.SessionID, nil, testSenderIP)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d", cancel.Code)
	}
	_ = waitReceiveState(t, events, ReceiveCancelled)
	close(body.release)
	select {
	case <-uploadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("upload did not finish after cancel")
	}

	for {
		select {
		case event := <-events:
			if event.SessionID == response.SessionID && (event.State == ReceiveFileProgress || event.State == ReceiveFileDone || event.State == ReceiveFailed) {
				t.Fatalf("file event after cancellation: %#v", event)
			}
		case <-time.After(100 * time.Millisecond):
			if sessions := service.Sessions(); len(sessions) != 0 {
				t.Fatalf("cancelled session remains in snapshot: %#v", sessions)
			}
			if _, err := os.Stat(filepath.Join(dir, "blocked.txt")); !os.IsNotExist(err) {
				t.Fatalf("cancelled file was published: %v", err)
			}
			assertNoTempFiles(t, dir)
			return
		}
	}
}

type blockingReadCloser struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingReadCloser() *blockingReadCloser {
	return &blockingReadCloser{started: make(chan struct{}), release: make(chan struct{})}
}

func (b *blockingReadCloser) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return 0, io.EOF
}

func (b *blockingReadCloser) Close() error { return nil }

func TestAcceptedAfterCancelIsNotEmitted(t *testing.T) {
	service, _, _ := newTestService(t, Config{Accept: true})
	sess, err := newSession(netip.MustParseAddr("192.168.1.20"), "fp", "fp", "sender", singleFile("a.txt", 1))
	if err != nil {
		t.Fatal(err)
	}
	events := service.ReceiveEvents()
	if !service.cancelReceiveSession(sess, errors.New("cancel")) {
		t.Fatal("cancel did not win")
	}
	_ = waitReceiveState(t, events, ReceiveCancelled)
	_, _ = service.acceptOfferedSession(sess)
	select {
	case event := <-events:
		t.Fatalf("accepted event after cancellation: %#v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestMultiFileCancelDoesNotEmitLaterFileEvents(t *testing.T) {
	service, _, _ := newTestService(t, Config{Accept: true})
	files := map[string]v2.FileMetadata{
		"first":  {ID: "first", FileName: "first.txt", Size: 1},
		"second": {ID: "second", FileName: "second.txt", Size: 1},
	}
	sess, err := newSession(netip.MustParseAddr("192.168.1.20"), "fp", "fp", "sender", files)
	if err != nil {
		t.Fatal(err)
	}
	events := service.ReceiveEvents()
	if _, err := service.acceptOfferedSession(sess); err != nil {
		t.Fatal(err)
	}
	if event := waitReceiveState(t, events, ReceiveAccepted); event.SessionID != sess.id {
		t.Fatalf("unexpected accepted event: %#v", event)
	}
	if _, ok := service.startReceiveFile(sess, "first"); !ok {
		t.Fatal("first file did not start")
	}
	if _, ok := service.startReceiveFile(sess, "second"); !ok {
		t.Fatal("second file did not start")
	}
	for range 2 {
		if event := waitReceiveEvent(t, events); event.State != ReceiveFileStarted {
			t.Fatalf("unexpected start event: %#v", event)
		}
	}
	if !service.completeReceiveFile(sess, "first", "first.txt", "final-first", 1) {
		t.Fatal("first file did not complete")
	}
	if event := waitReceiveState(t, events, ReceiveFileDone); event.FileID != "first" {
		t.Fatalf("unexpected done event: %#v", event)
	}
	if !service.cancelReceiveSession(sess, errors.New("cancel")) {
		t.Fatal("cancel did not win with one file remaining")
	}
	if event := waitReceiveState(t, events, ReceiveCancelled); event.Err == nil {
		t.Fatalf("cancel event has no reason: %#v", event)
	}

	service.progressReceiveFile(sess, "second", "second.txt", 1, 1)
	if service.completeReceiveFile(sess, "second", "second.txt", "final-second", 1) {
		t.Fatal("second file completed after cancellation")
	}
	service.failReceiveFile(sess, "second", "second.txt", errors.New("late failure"))
	select {
	case event := <-events:
		t.Fatalf("late file event after cancellation: %#v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestReceiveEventsDropDoesNotAffectSnapshot(t *testing.T) {
	service, mux, _ := newTestService(t, Config{Accept: true})
	service.events = make(chan ReceiveEvent, 1)
	content := []byte("hello")
	response := prepareFiles(t, mux, "sender", map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "small.txt", Size: uint64(len(content))},
	})
	upload := uploadFile(t, mux, response.SessionID, "file", response.Files["file"], content, testSenderIP)
	if upload.Code != http.StatusOK {
		t.Fatalf("upload status = %d", upload.Code)
	}
	sessions := service.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 || sessions[0].Files[0].State != ReceiveFileStateDone {
		t.Fatalf("snapshot lost despite dropped events: %#v", sessions)
	}
}

func waitReceiveState(t *testing.T, events <-chan ReceiveEvent, state ReceiveState) ReceiveEvent {
	t.Helper()
	deadline := time.After(2 * time.Second)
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
	case <-time.After(2 * time.Second):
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

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
