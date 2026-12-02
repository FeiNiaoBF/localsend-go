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
	"strings"
	"testing"
	"time"

	"localsend-go/internal/discovery"
	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func TestAppLifecycle(t *testing.T) {
	requireMulticastInterface(t)
	application := newTestApp(t, "info", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	if application.Port() == 0 {
		t.Fatal("Port() returned 0")
	}
	if application.Info().Port != application.Port() {
		t.Fatalf("Info().Port = %d, want %d", application.Info().Port, application.Port())
	}

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()
	waitForHTTP(t, fmt.Sprintf("http://127.0.0.1:%d%s", application.Port(), v2.InfoPath))

	response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", application.Port(), v2.InfoPath))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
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
			t.Fatalf("Run() error = %v", err)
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
		t.Fatal("event channel did not close")
	}
}

func TestAppsDiscoverEachOther(t *testing.T) {
	requireMulticastInterface(t)
	tests := []struct {
		name          string
		first, second v2.Protocol
	}{
		{name: "http", first: v2.ProtocolHTTP, second: v2.ProtocolHTTP},
		{name: "https", first: v2.ProtocolHTTPS, second: v2.ProtocolHTTPS},
		{name: "mixed", first: v2.ProtocolHTTP, second: v2.ProtocolHTTPS},
	}
	group := testMulticastGroup
	multicastPort := freeUDPPort(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			first := newTestApp(t, "alpha", test.first, group, multicastPort)
			second := newTestApp(t, "beta", test.second, group, multicastPort)
			stopFirst := startApp(t, first)
			stopSecond := startApp(t, second)

			firstSawSecond := waitForConfirmedPeer(t, first, "beta", 10*time.Second)
			secondSawFirst := waitForConfirmedPeer(t, second, "alpha", 10*time.Second)
			if firstSawSecond.Fingerprint != second.Info().Fingerprint {
				t.Errorf("first saw %s, want %s", firstSawSecond.Fingerprint, second.Info().Fingerprint)
			}
			if secondSawFirst.Fingerprint != first.Info().Fingerprint {
				t.Errorf("second saw %s, want %s", secondSawFirst.Fingerprint, first.Info().Fingerprint)
			}
			if address, ok := firstSawSecond.PrimaryAddress(); !ok || address.Port != second.Port() || address.Protocol != test.second {
				t.Errorf("first saw address %#v, want port %d protocol %s", address, second.Port(), test.second)
			}
			if address, ok := secondSawFirst.PrimaryAddress(); !ok || address.Port != first.Port() || address.Protocol != test.first {
				t.Errorf("second saw address %#v, want port %d protocol %s", address, first.Port(), test.first)
			}

			target, err := first.ResolveTarget(context.Background(), "beta", "", time.Second)
			if err != nil {
				t.Fatalf("ResolveTarget(beta): %v", err)
			}
			if target.Addresses[0].Port != second.Port() {
				t.Errorf("resolved address = %#v, want port %d", target.Addresses[0], second.Port())
			}
			stopFirst()
			stopSecond()
		})
	}
}

func TestAppSendReceiveOverPinnedHTTPS(t *testing.T) {
	requireMulticastInterface(t)
	receiveDir := t.TempDir()
	receiver := newReceiveApp(t, v2.ProtocolHTTPS, ReceiveApprovalAuto, 0, receiveDir)
	startApp(t, receiver)

	targetURL := fmt.Sprintf("https://127.0.0.1:%d", receiver.Port())
	sender := newTestApp(t, "sender", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = sender.Close() })

	content := []byte("sent over pinned HTTPS")
	path := filepath.Join(t.TempDir(), "sent.txt")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	wrong, err := sender.ResolveTarget(context.Background(), targetURL, "0000000000000000000000000000000000000000000000000000000000000000", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.Send(context.Background(), wrong, []string{path}, nil); err == nil {
		t.Fatal("send with a wrong fingerprint succeeded")
	}
	if _, err := os.Stat(filepath.Join(receiveDir, "sent.txt")); !os.IsNotExist(err) {
		t.Fatalf("wrong fingerprint created a file: %v", err)
	}

	target, err := sender.ResolveTarget(context.Background(), targetURL, receiver.Info().Fingerprint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	result, err := sender.Send(context.Background(), target, []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || !result.Files[0].Uploaded {
		t.Fatalf("send result = %#v", result)
	}
	received, err := os.ReadFile(filepath.Join(receiveDir, "sent.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(received, content) {
		t.Fatalf("received content = %q, want %q", received, content)
	}

	var states []ReceiveState
	for {
		event := waitAppReceiveEvent(t, receiver.ReceiveEvents())
		states = append(states, event.State)
		if event.State == ReceiveSessionDone {
			break
		}
	}
	for _, state := range []ReceiveState{ReceiveAccepted, ReceiveFileStarted, ReceiveFileProgress, ReceiveFileDone, ReceiveSessionDone} {
		if !containsAppState(states, state) {
			t.Errorf("events = %v, missing %s", states, state)
		}
	}
	sessions := receiver.Sessions()
	if len(sessions) != 1 || sessions[0].State != ReceiveSessionDone || len(sessions[0].Files) != 1 {
		t.Fatalf("sessions = %#v", sessions)
	}
	file := sessions[0].Files[0]
	if file.State != ReceiveFileStateDone || file.Bytes != int64(len(content)) || file.Path != filepath.Join(receiveDir, "sent.txt") {
		t.Fatalf("file snapshot = %#v", file)
	}
}

func TestAppReceiveOfferCommands(t *testing.T) {
	requireMulticastInterface(t)
	t.Run("accept, errors and cancel", func(t *testing.T) {
		receiveDir := t.TempDir()
		application := newReceiveApp(t, v2.ProtocolHTTP, ReceiveApprovalAsk, time.Second, receiveDir)
		startApp(t, application)

		base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
		pending := startAppPrepare(t, base, "offer.txt", []byte("offer accept"))
		offered := waitAppReceiveState(t, application.ReceiveEvents(), ReceiveOffered)
		if offered.SessionID == "" || offered.SenderAlias != "sender" {
			t.Fatalf("offered event = %#v", offered)
		}
		if sessions := application.Sessions(); len(sessions) != 1 || sessions[0].State != ReceiveOffered {
			t.Fatalf("offered sessions = %#v", sessions)
		}

		if err := application.AcceptTransfer("missing"); !errors.Is(err, ErrReceiveOfferNotFound) {
			t.Fatalf("accept missing = %v, want ErrReceiveOfferNotFound", err)
		}
		if err := application.RejectTransfer("missing"); !errors.Is(err, ErrReceiveOfferNotFound) {
			t.Fatalf("reject missing = %v, want ErrReceiveOfferNotFound", err)
		}
		if err := application.CancelReceive("missing"); !errors.Is(err, ErrReceiveSessionNotFound) {
			t.Fatalf("cancel missing = %v, want ErrReceiveSessionNotFound", err)
		}
		if err := application.CancelReceive(offered.SessionID); !errors.Is(err, ErrReceiveSessionNotActive) {
			t.Fatalf("cancel offered = %v, want ErrReceiveSessionNotActive", err)
		}
		if err := application.AcceptTransfer(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		prepared := finishAppPrepare(t, pending)
		if prepared.Files["file"] == "" {
			t.Fatalf("prepared = %#v", prepared)
		}
		if err := application.AcceptTransfer(offered.SessionID); !errors.Is(err, ErrReceiveOfferNotPending) {
			t.Fatalf("repeat accept = %v, want ErrReceiveOfferNotPending", err)
		}
		if err := application.RejectTransfer(offered.SessionID); !errors.Is(err, ErrReceiveOfferNotPending) {
			t.Fatalf("reject accepted = %v, want ErrReceiveOfferNotPending", err)
		}
		if response := postAppUpload(t, base, prepared.SessionID, prepared.Files["file"], []byte("offer accept")); response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			t.Fatalf("upload status = %d", response.StatusCode)
		} else {
			_ = response.Body.Close()
		}
		if got, err := os.ReadFile(filepath.Join(receiveDir, "offer.txt")); err != nil || string(got) != "offer accept" {
			t.Fatalf("offer.txt = %q, %v", got, err)
		}
	})

	t.Run("cancel accepted session", func(t *testing.T) {
		application := newReceiveApp(t, v2.ProtocolHTTP, ReceiveApprovalAsk, time.Second, t.TempDir())
		startApp(t, application)
		base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
		pending := startAppPrepare(t, base, "cancel.txt", []byte("cancel"))
		offered := waitAppReceiveState(t, application.ReceiveEvents(), ReceiveOffered)
		if err := application.AcceptTransfer(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		_ = finishAppPrepare(t, pending)
		if err := application.CancelReceive(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		_ = waitAppReceiveState(t, application.ReceiveEvents(), ReceiveCancelled)
		if sessions := application.Sessions(); len(sessions) != 0 {
			t.Fatalf("cancelled session remains: %#v", sessions)
		}
	})

	t.Run("reject", func(t *testing.T) {
		receiveDir := t.TempDir()
		application := newReceiveApp(t, v2.ProtocolHTTP, ReceiveApprovalAsk, time.Second, receiveDir)
		startApp(t, application)
		base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
		pending := startAppPrepare(t, base, "offer.txt", []byte("reject me"))
		offered := waitAppReceiveState(t, application.ReceiveEvents(), ReceiveOffered)
		if err := application.RejectTransfer(offered.SessionID); err != nil {
			t.Fatal(err)
		}
		response := finishAppPrepareResponse(t, pending)
		defer response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("prepare status = %d, want 403", response.StatusCode)
		}
		if sessions := application.Sessions(); len(sessions) != 0 {
			t.Fatalf("rejected session remains: %#v", sessions)
		}
		if _, err := os.Stat(filepath.Join(receiveDir, "offer.txt")); !os.IsNotExist(err) {
			t.Fatalf("rejected file exists: %v", err)
		}
	})
}

func TestAppReceiveDisabled(t *testing.T) {
	application := newTestApp(t, "no-receive", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = application.Close() })
	select {
	case _, ok := <-application.ReceiveEvents():
		if ok {
			t.Fatal("disabled receive event channel is open")
		}
	case <-time.After(time.Second):
		t.Fatal("disabled receive event channel is not closed")
	}
	if sessions := application.Sessions(); len(sessions) != 0 {
		t.Fatalf("sessions = %#v", sessions)
	}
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

func TestAppNewValidation(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "invalid protocol",
			cfg:  Config{Alias: "app", Protocol: "ftp", IdentityDir: t.TempDir()},
		},
		{
			name: "approval without receive directory",
			cfg:  Config{Alias: "app", ReceiveApproval: ReceiveApprovalAsk, IdentityDir: t.TempDir()},
		},
		{
			name: "accept without receive directory",
			cfg:  Config{Alias: "app", AcceptTransfers: true, IdentityDir: t.TempDir()},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := New(test.cfg); err == nil {
				t.Fatal("New accepted invalid config")
			}
		})
	}
}

func TestResolveTargetURL(t *testing.T) {
	application := newTestApp(t, "resolver", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = application.Close() })
	fingerprint := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	target, err := application.ResolveTarget(context.Background(), "https://127.0.0.1:4444", fingerprint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if target.Fingerprint != fingerprint || len(target.Addresses) != 1 || target.Addresses[0].Port != 4444 {
		t.Fatalf("target = %#v", target)
	}
	httpTarget, err := application.ResolveTarget(context.Background(), "http://127.0.0.1:4444", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if httpTarget.Fingerprint != "" || httpTarget.Addresses[0].Protocol != v2.ProtocolHTTP {
		t.Fatalf("http target = %#v", httpTarget)
	}

	invalid := []struct {
		name        string
		ref         string
		fingerprint string
	}{
		{name: "https without fingerprint", ref: "https://127.0.0.1:4444"},
		{name: "http with fingerprint", ref: "http://127.0.0.1:4444", fingerprint: fingerprint},
		{name: "path in URL", ref: "https://127.0.0.1:4444/api", fingerprint: fingerprint},
		{name: "hostname target", ref: "https://example.com:4444", fingerprint: fingerprint},
		{name: "zero port", ref: "https://127.0.0.1:0", fingerprint: fingerprint},
		{name: "invalid alias fingerprint", ref: "peer", fingerprint: "not-a-fingerprint"},
		{name: "empty target", ref: ""},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := application.ResolveTarget(context.Background(), test.ref, test.fingerprint, 10*time.Millisecond); err == nil {
				t.Fatal("ResolveTarget accepted invalid input")
			}
		})
	}
}

func TestResolveDiscoveredTarget(t *testing.T) {
	httpsAddress := discovery.Address{IP: netip.MustParseAddr("192.168.1.20"), Port: 53317, Protocol: v2.ProtocolHTTPS}
	httpAddress := discovery.Address{IP: netip.MustParseAddr("192.168.1.20"), Port: 53318, Protocol: v2.ProtocolHTTP}
	fingerprint := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	confirmed := Device{
		Alias:               "peer",
		Fingerprint:         fingerprint,
		Confirmed:           true,
		FingerprintVerified: true,
		Addresses:           []discovery.Address{httpAddress, httpsAddress},
	}

	t.Run("confirmed HTTPS prefers pinned address", func(t *testing.T) {
		target, err := resolveTarget(context.Background(), []Device{confirmed}, closedEvents(), fingerprint, "", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if target.Fingerprint != fingerprint || len(target.Addresses) != 1 || target.Addresses[0].Protocol != v2.ProtocolHTTPS {
			t.Fatalf("target = %#v", target)
		}
	})

	t.Run("unconfirmed HTTPS is rejected", func(t *testing.T) {
		device := confirmed
		device.Confirmed = false
		if _, err := resolveTarget(context.Background(), []Device{device}, closedEvents(), "peer", "", 50*time.Millisecond); err == nil {
			t.Fatal("unconfirmed HTTPS device was accepted")
		}
	})

	t.Run("unverified HTTPS is rejected", func(t *testing.T) {
		device := confirmed
		device.FingerprintVerified = false
		if _, err := resolveTarget(context.Background(), []Device{device}, closedEvents(), fingerprint, "", time.Second); err == nil {
			t.Fatal("unverified HTTPS device was accepted")
		}
	})

	t.Run("HTTP-only device has no fingerprint", func(t *testing.T) {
		device := Device{Alias: "http-peer", Addresses: []discovery.Address{httpAddress}}
		target, err := resolveTarget(context.Background(), []Device{device}, closedEvents(), "http-peer", "", 50*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if target.Fingerprint != "" || target.Addresses[0].Protocol != v2.ProtocolHTTP {
			t.Fatalf("target = %#v", target)
		}
	})

	t.Run("removed device is dropped", func(t *testing.T) {
		events := make(chan Event, 1)
		events <- Event{Device: confirmed, Removed: true}
		close(events)
		if _, err := resolveTarget(context.Background(), []Device{confirmed}, events, "peer", "", time.Second); err == nil {
			t.Fatal("removed device was resolved")
		}
	})

	t.Run("ambiguous alias lists fingerprints", func(t *testing.T) {
		other := confirmed
		other.Fingerprint = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
		_, err := resolveTarget(context.Background(), []Device{confirmed, other}, closedEvents(), "peer", "", 10*time.Millisecond)
		if err == nil || !contains(err.Error(), fingerprint) || !contains(err.Error(), other.Fingerprint) {
			t.Fatalf("error = %v, want both fingerprints", err)
		}
	})

	t.Run("waits for fingerprint verification", func(t *testing.T) {
		unconfirmed := confirmed
		unconfirmed.Confirmed = false
		events := make(chan Event, 1)
		events <- Event{Device: confirmed}
		close(events)
		target, err := resolveTarget(context.Background(), []Device{unconfirmed}, events, fingerprint, "", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if target.Fingerprint != fingerprint {
			t.Fatalf("target = %#v", target)
		}
	})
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

func newReceiveApp(t *testing.T, protocol v2.Protocol, approval ReceiveApproval, offerTimeout time.Duration, receiveDir string) *App {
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
		ReceiveApproval: approval,
		OfferTimeout:    offerTimeout,
		Logger:          testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return application
}

func startApp(t *testing.T, application *App) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(ctx) }()
	var stopped bool
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-runErr:
			if err != nil {
				t.Errorf("Run() error = %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not stop")
		}
	}
	t.Cleanup(stop)
	if application.Info().Protocol == v2.ProtocolHTTPS {
		waitForHTTPS(t, fmt.Sprintf("https://127.0.0.1:%d%s", application.Port(), v2.InfoPath))
	} else {
		waitForHTTP(t, fmt.Sprintf("http://127.0.0.1:%d%s", application.Port(), v2.InfoPath))
	}
	return stop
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

func startAppPrepare(t *testing.T, base, fileName string, content []byte) <-chan appPrepareResult {
	t.Helper()
	body, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: fileName, Size: uint64(len(content))},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan appPrepareResult, 1)
	go func() {
		response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(body))
		done <- appPrepareResult{response: response, err: err}
	}()
	return done
}

type appPrepareResult struct {
	response *http.Response
	err      error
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
		t.Fatalf("prepare status = %d; body: %s", response.StatusCode, body)
	}
	var prepared v2.PrepareUploadResponse
	if err := json.NewDecoder(response.Body).Decode(&prepared); err != nil {
		t.Fatal(err)
	}
	return prepared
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

func waitForHTTPS(t *testing.T, target string) {
	t.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: security.DiscoveryClientTLSConfig(identity)}}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := client.Get(target)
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
			return ReceiveEvent{}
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

func closedEvents() <-chan Event {
	events := make(chan Event)
	close(events)
	return events
}

func contains(value, fragment string) bool {
	return strings.Contains(value, fragment)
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
	if testing.Short() {
		t.Skip("multicast integration test")
	}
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
