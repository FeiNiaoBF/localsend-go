package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"localsend-go/internal/discovery"
	v2 "localsend-go/internal/protocol/v2"
)

func TestAppInfoOnEphemeralPort(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	application := newTestApp(t, "info", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	if application.Port() == 0 {
		t.Fatal("app has no bound port")
	}
	if application.Info().Port != application.Port() {
		t.Fatalf("Info().Port = %d, want bound port %d", application.Info().Port, application.Port())
	}

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	var response *http.Response
	var err error
	for {
		response, err = http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", application.Port(), v2.InfoPath))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /info did not become reachable: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /info status = %d, want 200", response.StatusCode)
	}
	var info v2.RegisterResponse
	if err := json.NewDecoder(response.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.Alias != "info" {
		t.Errorf("alias = %q, want info", info.Alias)
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	select {
	case _, ok := <-application.Events():
		if ok {
			t.Fatal("event channel remained open after Run returned")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event channel did not close after Run returned")
	}
}

func TestAppsDiscoverEachOther(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	tests := []struct {
		name          string
		first, second v2.Protocol
	}{
		{name: "http", first: v2.ProtocolHTTP, second: v2.ProtocolHTTP},
		{name: "https", first: v2.ProtocolHTTPS, second: v2.ProtocolHTTPS},
		{name: "mixed-http-https", first: v2.ProtocolHTTP, second: v2.ProtocolHTTPS},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			runAppPair(t, test.first, test.second)
		})
	}
}

func runAppPair(t *testing.T, firstProtocol, secondProtocol v2.Protocol) {
	t.Helper()

	group := testMulticastGroup
	multicastPort := freeUDPPort(t)
	first := newTestApp(t, "alpha", firstProtocol, group, multicastPort)
	second := newTestApp(t, "beta", secondProtocol, group, multicastPort)

	firstCtx, stopFirst := context.WithCancel(context.Background())
	secondCtx, stopSecond := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	secondErr := make(chan error, 1)
	go func() { firstErr <- first.Run(firstCtx) }()
	go func() { secondErr <- second.Run(secondCtx) }()
	t.Cleanup(func() {
		stopFirst()
		stopSecond()
		waitAppStop(t, firstErr)
		waitAppStop(t, secondErr)
	})

	firstSawSecond := waitForConfirmedPeer(t, first, "beta", 10*time.Second)
	secondSawFirst := waitForConfirmedPeer(t, second, "alpha", 10*time.Second)

	if firstSawSecond.Fingerprint != second.Info().Fingerprint {
		t.Errorf("first saw fingerprint %s, want %s", firstSawSecond.Fingerprint, second.Info().Fingerprint)
	}
	if secondSawFirst.Fingerprint != first.Info().Fingerprint {
		t.Errorf("second saw fingerprint %s, want %s", secondSawFirst.Fingerprint, first.Info().Fingerprint)
	}
	if address, ok := firstSawSecond.PrimaryAddress(); !ok || address.Port != second.Port() || address.Protocol != secondProtocol {
		t.Errorf("first saw address %#v, want port %d and protocol %s", address, second.Port(), secondProtocol)
	}
	if address, ok := secondSawFirst.PrimaryAddress(); !ok || address.Port != first.Port() || address.Protocol != firstProtocol {
		t.Errorf("second saw address %#v, want port %d and protocol %s", address, first.Port(), firstProtocol)
	}

	target, err := first.ResolveTarget(context.Background(), "beta", "", time.Second)
	if err != nil {
		t.Fatalf("ResolveTarget(beta): %v", err)
	}
	if target.Addresses[0].Port != second.Port() {
		t.Errorf("resolved target address = %#v, want port %d", target.Addresses[0], second.Port())
	}
}

func TestAppReceivesFile(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newTestReceiveApp(t, receiveDir)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		waitAppStop(t, runErr)
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	waitForHTTP(t, base+v2.InfoPath)

	content := []byte("receive me")
	files := map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "received.txt", Size: uint64(len(content))},
	}
	prepare, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: files,
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(prepare))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("prepare status = %d", response.StatusCode)
	}
	var prepared v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&prepared); err != nil {
		t.Fatal(err)
	}

	query := url.Values{}
	query.Set("sessionId", prepared.SessionID)
	query.Set("fileId", "file")
	query.Set("token", prepared.Files["file"])
	upload, err := http.Post(base+v2.UploadPath+"?"+query.Encode(), "application/octet-stream", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer upload.Body.Close()
	if upload.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", upload.StatusCode)
	}

	got, err := os.ReadFile(filepath.Join(receiveDir, "received.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("received content = %q, want %q", got, content)
	}
}

func TestReceiveEventsClosedWhenDisabled(t *testing.T) {
	application := newTestApp(t, "no-receive", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = application.Close() })

	events := application.ReceiveEvents()
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("disabled receive event channel is open")
		}
	case <-time.After(time.Second):
		t.Fatal("disabled receive event channel is not closed")
	}
	if sessions := application.Sessions(); len(sessions) != 0 {
		t.Fatalf("disabled receive sessions = %#v", sessions)
	}
}

func TestAppReceiveEventsAndSessions(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newTestReceiveApp(t, receiveDir)
	events := application.ReceiveEvents()
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		waitAppStop(t, runErr)
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	waitForHTTP(t, base+v2.InfoPath)

	content := []byte("receive events")
	prepare, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "events.txt", Size: uint64(len(content))},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(prepare))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("prepare status = %d", response.StatusCode)
	}
	var prepared v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&prepared); err != nil {
		t.Fatal(err)
	}
	accepted := waitAppReceiveState(t, events, ReceiveAccepted)
	if accepted.SessionID != prepared.SessionID || accepted.SenderFingerprint != "sender-fingerprint" {
		t.Fatalf("unexpected accepted event: %#v", accepted)
	}

	query := url.Values{}
	query.Set("sessionId", prepared.SessionID)
	query.Set("fileId", "file")
	query.Set("token", prepared.Files["file"])
	upload, err := http.Post(base+v2.UploadPath+"?"+query.Encode(), "application/octet-stream", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer upload.Body.Close()
	if upload.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", upload.StatusCode)
	}

	states := make([]ReceiveState, 0)
	for {
		event := waitAppReceiveEvent(t, events)
		states = append(states, event.State)
		if event.State == ReceiveSessionDone {
			break
		}
	}
	for _, state := range []ReceiveState{ReceiveFileStarted, ReceiveFileProgress, ReceiveFileDone, ReceiveSessionDone} {
		if !containsAppState(states, state) {
			t.Fatalf("events = %v, missing %s", states, state)
		}
	}

	sessions := application.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 {
		t.Fatalf("unexpected sessions: %#v", sessions)
	}
	file := sessions[0].Files[0]
	if file.State != ReceiveFileStateDone || file.Bytes != int64(len(content)) || file.Path != filepath.Join(receiveDir, "events.txt") {
		t.Fatalf("unexpected file snapshot: %#v", file)
	}
}

func waitAppReceiveState(t *testing.T, events <-chan ReceiveEvent, state ReceiveState) ReceiveEvent {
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
		}
	}
}

func waitAppReceiveEvent(t *testing.T, events <-chan ReceiveEvent) ReceiveEvent {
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

func containsAppState(states []ReceiveState, want ReceiveState) bool {
	for _, state := range states {
		if state == want {
			return true
		}
	}
	return false
}

func TestAppReceiveOfferAccept(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newAskReceiveApp(t, receiveDir, time.Second)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)

	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("offer accept"))
	offered := waitAppReceiveState(t, events, ReceiveOffered)
	if offered.SessionID == "" || offered.SenderAlias != "sender" {
		t.Fatalf("unexpected offered event: %#v", offered)
	}
	sessions := application.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveOffered {
		t.Fatalf("unexpected offered sessions: %#v", sessions)
	}
	if err := application.AcceptTransfer(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	prepared := finishAppPrepare(t, pending)
	if prepared.SessionID != offered.SessionID || prepared.Files["file"] == "" {
		t.Fatalf("unexpected prepare response: %#v", prepared)
	}
	content := []byte("offer accept")
	upload := postAppUpload(t, base, prepared.SessionID, prepared.Files["file"], content)
	if upload.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", upload.StatusCode)
	}
	got, err := os.ReadFile(filepath.Join(receiveDir, "offer.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
}

func TestAppReceiveOfferReject(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newAskReceiveApp(t, receiveDir, time.Second)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("reject me"))
	offered := waitAppReceiveState(t, events, ReceiveOffered)
	if err := application.RejectTransfer(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	response := finishAppPrepareResponse(t, pending)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", response.StatusCode)
	}
	_ = response.Body.Close()
	if len(application.Sessions()) != 0 {
		t.Fatalf("rejected session remains: %#v", application.Sessions())
	}
	if _, err := os.Stat(filepath.Join(receiveDir, "offer.txt")); !os.IsNotExist(err) {
		t.Fatalf("rejected file exists: %v", err)
	}
}

func TestAppReceiveOfferTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newAskReceiveApp(t, receiveDir, 20*time.Millisecond)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("timeout"))
	_ = waitAppReceiveState(t, events, ReceiveOffered)
	response := finishAppPrepareResponse(t, pending)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", response.StatusCode)
	}
	_ = response.Body.Close()
	if len(application.Sessions()) != 0 {
		t.Fatalf("timed-out session remains: %#v", application.Sessions())
	}
}

func TestAppCancelReceive(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newAskReceiveApp(t, receiveDir, time.Second)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("cancel"))
	offered := waitAppReceiveState(t, events, ReceiveOffered)
	if err := application.AcceptTransfer(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = finishAppPrepare(t, pending)
	if err := application.CancelReceive(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = waitAppReceiveState(t, events, ReceiveCancelled)
	if len(application.Sessions()) != 0 {
		t.Fatalf("cancelled session remains: %#v", application.Sessions())
	}
}

func TestAppCancelReceiveDuringUpload(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	application := newAskReceiveApp(t, receiveDir, time.Second)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("blocked"))
	offered := waitAppReceiveState(t, events, ReceiveOffered)
	if err := application.AcceptTransfer(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	prepared := finishAppPrepare(t, pending)

	body := newAppBlockingReader()
	query := url.Values{}
	query.Set("sessionId", prepared.SessionID)
	query.Set("fileId", "file")
	query.Set("token", prepared.Files["file"])
	request, err := http.NewRequest(http.MethodPost, base+v2.UploadPath+"?"+query.Encode(), body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	uploadDone := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if response != nil {
			_ = response.Body.Close()
		}
		uploadDone <- err
	}()
	_ = waitAppReceiveState(t, events, ReceiveFileStarted)
	if err := application.CancelReceive(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = waitAppReceiveState(t, events, ReceiveCancelled)
	close(body.release)
	select {
	case <-uploadDone:
	case <-time.After(3 * time.Second):
		t.Fatal("upload did not finish after cancel")
	}
	if _, err := os.Stat(filepath.Join(receiveDir, "offer.txt")); !os.IsNotExist(err) {
		t.Fatalf("cancelled file exists: %v", err)
	}
	if len(application.Sessions()) != 0 {
		t.Fatalf("cancelled session remains: %#v", application.Sessions())
	}
}

type appBlockingReader struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func newAppBlockingReader() *appBlockingReader {
	return &appBlockingReader{started: make(chan struct{}), release: make(chan struct{})}
}

func (b *appBlockingReader) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return 0, io.EOF
}

func (b *appBlockingReader) Close() error { return nil }

func TestAppReceiveCommandErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	application := newAskReceiveApp(t, t.TempDir(), time.Second)
	events := application.ReceiveEvents()
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	pending := startAppPrepare(t, base, []byte("errors"))
	offered := waitAppReceiveState(t, events, ReceiveOffered)

	if err := application.AcceptTransfer("missing"); !errors.Is(err, ErrReceiveOfferNotFound) {
		t.Fatalf("accept missing error = %v, want ErrReceiveOfferNotFound", err)
	}
	if err := application.RejectTransfer("missing"); !errors.Is(err, ErrReceiveOfferNotFound) {
		t.Fatalf("reject missing error = %v, want ErrReceiveOfferNotFound", err)
	}
	if err := application.CancelReceive("missing"); !errors.Is(err, ErrReceiveSessionNotFound) {
		t.Fatalf("cancel missing error = %v, want ErrReceiveSessionNotFound", err)
	}
	if err := application.CancelReceive(offered.SessionID); !errors.Is(err, ErrReceiveSessionNotActive) {
		t.Fatalf("cancel offered error = %v, want ErrReceiveSessionNotActive", err)
	}
	if err := application.AcceptTransfer(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = finishAppPrepare(t, pending)
	if err := application.AcceptTransfer(offered.SessionID); !errors.Is(err, ErrReceiveOfferNotPending) {
		t.Fatalf("repeat accept error = %v, want ErrReceiveOfferNotPending", err)
	}
	if err := application.RejectTransfer(offered.SessionID); !errors.Is(err, ErrReceiveOfferNotPending) {
		t.Fatalf("reject accepted error = %v, want ErrReceiveOfferNotPending", err)
	}
	if err := application.CancelReceive(offered.SessionID); err != nil {
		t.Fatal(err)
	}
	_ = waitAppReceiveState(t, events, ReceiveCancelled)
}

func TestAppReceiveCommandsDisabled(t *testing.T) {
	application := newTestApp(t, "no-receive", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = application.Close() })
	for _, command := range []func(string) error{
		application.AcceptTransfer,
		application.RejectTransfer,
		application.CancelReceive,
	} {
		if err := command("missing"); !errors.Is(err, ErrReceiveDisabled) {
			t.Fatalf("command error = %v, want ErrReceiveDisabled", err)
		}
	}
}

func TestAppReceiveApprovalDeny(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	application := newDenyReceiveApp(t, t.TempDir())
	startReceiveApp(t, application)
	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	response := postAppPrepare(t, base, []byte("deny"))
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("prepare status = %d, want 403", response.StatusCode)
	}
}

func newAskReceiveApp(t *testing.T, receiveDir string, offerTimeout time.Duration) *App {
	t.Helper()
	application, err := New(Config{
		Alias:           "receiver",
		DeviceType:      v2.DeviceHeadless,
		Protocol:        v2.ProtocolHTTP,
		Port:            0,
		MulticastGroup:  testMulticastGroup,
		MulticastPort:   freeUDPPort(t),
		IdentityDir:     t.TempDir(),
		ReceiveDir:      receiveDir,
		ReceiveApproval: ReceiveApprovalAsk,
		OfferTimeout:    offerTimeout,
		Logger:          testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return application
}

func newDenyReceiveApp(t *testing.T, receiveDir string) *App {
	t.Helper()
	application, err := New(Config{
		Alias:          "receiver",
		DeviceType:     v2.DeviceHeadless,
		Protocol:       v2.ProtocolHTTP,
		Port:           0,
		MulticastGroup: testMulticastGroup,
		MulticastPort:  freeUDPPort(t),
		IdentityDir:    t.TempDir(),
		ReceiveDir:     receiveDir,
		Logger:         testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return application
}

func startReceiveApp(t *testing.T, application *App) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		waitAppStop(t, runErr)
	})
	waitForHTTP(t, fmt.Sprintf("http://127.0.0.1:%d%s", application.Port(), v2.InfoPath))
}

type appPrepareResult struct {
	response *http.Response
	err      error
}

func startAppPrepare(t *testing.T, base string, content []byte) <-chan appPrepareResult {
	t.Helper()
	files := map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "offer.txt", Size: uint64(len(content))},
	}
	payload, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: files,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan appPrepareResult, 1)
	go func() {
		response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(payload))
		done <- appPrepareResult{response: response, err: err}
	}()
	return done
}

func finishAppPrepareResponse(t *testing.T, pending <-chan appPrepareResult) *http.Response {
	t.Helper()
	select {
	case result := <-pending:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.response
	case <-time.After(3 * time.Second):
		t.Fatal("prepare-upload did not finish")
		return nil
	}
}

func finishAppPrepare(t *testing.T, pending <-chan appPrepareResult) v2.PrepareUploadResponse {
	t.Helper()
	response := finishAppPrepareResponse(t, pending)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("prepare status = %d, body = %s", response.StatusCode, body)
	}
	var prepared v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&prepared); err != nil {
		t.Fatal(err)
	}
	return prepared
}

func postAppPrepare(t *testing.T, base string, content []byte) *http.Response {
	t.Helper()
	files := map[string]v2.FileMetadata{
		"file": {ID: "file", FileName: "deny.txt", Size: uint64(len(content))},
	}
	payload, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: files,
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func postAppUpload(t *testing.T, base, sessionID, token string, content []byte) *http.Response {
	t.Helper()
	query := url.Values{}
	query.Set("sessionId", sessionID)
	query.Set("fileId", "file")
	query.Set("token", token)
	response, err := http.Post(base+v2.UploadPath+"?"+query.Encode(), "application/octet-stream", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func waitForHTTP(t *testing.T, target string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := http.Get(target)
		if err == nil {
			_ = response.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s did not become reachable: %v", target, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func newTestReceiveApp(t *testing.T, receiveDir string) *App {
	t.Helper()
	return newTestReceiveAppProtocol(t, receiveDir, v2.ProtocolHTTP)
}

func newTestReceiveAppProtocol(t *testing.T, receiveDir string, protocol v2.Protocol) *App {
	t.Helper()
	application, err := New(Config{
		Alias:           "receiver",
		DeviceType:      v2.DeviceHeadless,
		Protocol:        protocol,
		Port:            0,
		MulticastGroup:  testMulticastGroup,
		MulticastPort:   freeUDPPort(t),
		IdentityDir:     t.TempDir(),
		ReceiveDir:      receiveDir,
		AcceptTransfers: true,
		Logger:          testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return application
}

func newTestApp(t *testing.T, alias string, protocol v2.Protocol, group netip.Addr, multicastPort uint16) *App {
	t.Helper()
	application, err := New(Config{
		Alias:          alias,
		DeviceType:     v2.DeviceHeadless,
		Protocol:       protocol,
		Port:           0,
		MulticastGroup: group,
		MulticastPort:  multicastPort,
		IdentityDir:    t.TempDir(),
		Logger:         testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return application
}

func waitForConfirmedPeer(t *testing.T, application *App, alias string, timeout time.Duration) discovery.Device {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case event, ok := <-application.Events():
			if !ok {
				t.Fatalf("event stream closed while waiting for %q", alias)
			}
			if event.Device.Alias == alias && event.Device.Confirmed {
				return event.Device
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; devices: %#v", alias, application.Devices())
		}
	}
}

func waitAppStop(t *testing.T, errs <-chan error) {
	t.Helper()
	select {
	case err := <-errs:
		if err != nil {
			t.Errorf("app stopped with error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("timed out waiting for app shutdown")
	}
}

var testMulticastGroup = netip.MustParseAddr("239.255.42.99")

func freeUDPPort(t *testing.T) uint16 {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	return uint16(port)
}

func requireMulticastInterface(t *testing.T) {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for i := range interfaces {
		iface := &interfaces[i]
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			if ipNet, ok := address.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				return
			}
		}
	}
	t.Skip("no multicast-capable IPv4 interface")
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1}))
}
