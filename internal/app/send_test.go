package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localsend-go/internal/discovery"
	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func TestTargetFromDeviceRequiresConfirmedHTTPS(t *testing.T) {
	fingerprint := strings.Repeat("A", 64)
	httpsAddress := discovery.Address{
		IP:       netip.MustParseAddr("192.168.1.20"),
		Port:     53317,
		Protocol: v2.ProtocolHTTPS,
	}
	httpAddress := discovery.Address{
		IP:       netip.MustParseAddr("192.168.1.20"),
		Port:     53318,
		Protocol: v2.ProtocolHTTP,
	}

	device := Device{
		Alias:               "peer",
		Fingerprint:         fingerprint,
		Confirmed:           true,
		FingerprintVerified: true,
		Addresses:           []discovery.Address{httpAddress, httpsAddress},
	}
	target, err := targetFromDevice(device, "")
	if err != nil {
		t.Fatal(err)
	}
	if target.Fingerprint != fingerprint || len(target.Addresses) != 1 || target.Addresses[0].Protocol != v2.ProtocolHTTPS {
		t.Fatalf("unexpected HTTPS target: %#v", target)
	}

	device.Confirmed = false
	if _, err := targetFromDevice(device, ""); err == nil {
		t.Fatal("unconfirmed HTTPS device was accepted")
	}
	device.Confirmed = true
	device.FingerprintVerified = false
	if deviceReadyForSend(device) {
		t.Fatal("unverified HTTPS device was ready for send")
	}
	if _, err := targetFromDevice(device, ""); err == nil {
		t.Fatal("unverified HTTPS device was accepted")
	}

	httpOnly := Device{Alias: "http-peer", Addresses: []discovery.Address{httpAddress}}
	target, err = targetFromDevice(httpOnly, "")
	if err != nil {
		t.Fatal(err)
	}
	if target.Fingerprint != "" || len(target.Addresses) != 1 || target.Addresses[0].Protocol != v2.ProtocolHTTP {
		t.Fatalf("unexpected HTTP target: %#v", target)
	}
}

func TestResolveTargetWaitsForFingerprintVerification(t *testing.T) {
	fingerprint := strings.Repeat("A", 64)
	address := discovery.Address{
		IP:       netip.MustParseAddr("192.168.1.20"),
		Port:     53317,
		Protocol: v2.ProtocolHTTPS,
	}
	unconfirmed := Device{
		Alias:       "peer",
		Fingerprint: fingerprint,
		Addresses:   []discovery.Address{address},
	}
	confirmed := unconfirmed
	confirmed.Confirmed = true
	confirmed.FingerprintVerified = true

	t.Run("alias", func(t *testing.T) {
		events := make(chan Event, 1)
		go func() {
			time.Sleep(50 * time.Millisecond)
			events <- Event{Device: confirmed}
			close(events)
		}()
		target, err := resolveTarget(context.Background(), []Device{unconfirmed}, events, "peer", "", 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if target.Fingerprint != fingerprint || target.Addresses[0].Protocol != v2.ProtocolHTTPS {
			t.Fatalf("unexpected target: %#v", target)
		}
	})

	t.Run("fingerprint", func(t *testing.T) {
		events := make(chan Event, 1)
		go func() {
			time.Sleep(50 * time.Millisecond)
			events <- Event{Device: confirmed}
			close(events)
		}()
		target, err := resolveTarget(context.Background(), []Device{unconfirmed}, events, fingerprint, "", 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if target.Fingerprint != fingerprint {
			t.Fatalf("unexpected target: %#v", target)
		}
	})
}

func TestResolveTargetDropsRemovedDevice(t *testing.T) {
	fingerprint := strings.Repeat("C", 64)
	device := Device{
		Alias:               "peer",
		Fingerprint:         fingerprint,
		Confirmed:           true,
		FingerprintVerified: true,
		Addresses: []discovery.Address{{
			IP:       netip.MustParseAddr("192.168.1.22"),
			Port:     53317,
			Protocol: v2.ProtocolHTTPS,
		}},
	}
	events := make(chan Event, 1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		events <- Event{Device: device, Removed: true}
		close(events)
	}()
	_, err := resolveTarget(context.Background(), []Device{device}, events, "peer", "", 2*time.Second)
	if err == nil {
		t.Fatal("removed device was still resolved")
	}
}

func TestResolveTargetReportsUnverifiedHTTPS(t *testing.T) {
	fingerprint := strings.Repeat("B", 64)
	device := Device{
		Alias:       "peer",
		Fingerprint: fingerprint,
		Addresses: []discovery.Address{{
			IP:       netip.MustParseAddr("192.168.1.21"),
			Port:     53317,
			Protocol: v2.ProtocolHTTPS,
		}},
	}
	_, err := resolveTarget(context.Background(), []Device{device}, make(chan Event), "peer", "", 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("error = %v, want not-confirmed message", err)
	}
}

func TestResolveTargetURL(t *testing.T) {
	application := newTestApp(t, "resolver", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	t.Cleanup(func() { _ = application.Close() })

	fingerprint := strings.Repeat("A", 64)
	target, err := application.ResolveTarget(context.Background(), "https://127.0.0.1:4444", fingerprint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if target.Fingerprint != fingerprint || len(target.Addresses) != 1 || target.Addresses[0].Port != 4444 {
		t.Fatalf("unexpected target: %#v", target)
	}

	if _, err := application.ResolveTarget(context.Background(), "https://127.0.0.1:4444", "", time.Second); err == nil {
		t.Fatal("HTTPS URL without fingerprint was accepted")
	}
	if _, err := application.ResolveTarget(context.Background(), "http://127.0.0.1:4444", fingerprint, time.Second); err == nil {
		t.Fatal("HTTP URL with fingerprint was accepted")
	}
	if _, err := application.ResolveTarget(context.Background(), "peer", "not-a-fingerprint", time.Second); err == nil {
		t.Fatal("invalid alias fingerprint was accepted")
	}
}

func TestAppSendHTTPSReceiver(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	receiveDir := t.TempDir()
	receiver := newTestReceiveAppProtocol(t, receiveDir, v2.ProtocolHTTPS)
	receiverCtx, stopReceiver := context.WithCancel(context.Background())
	receiverErr := make(chan error, 1)
	go func() { receiverErr <- receiver.Run(receiverCtx) }()
	t.Cleanup(func() {
		stopReceiver()
		waitAppStop(t, receiverErr)
	})

	targetURL := fmt.Sprintf("https://127.0.0.1:%d", receiver.Port())
	waitForHTTPS(t, targetURL+v2.InfoPath)

	sender, err := New(Config{
		Alias:          "sender",
		DeviceType:     v2.DeviceHeadless,
		Protocol:       v2.ProtocolHTTP,
		Port:           0,
		MulticastGroup: testMulticastGroup,
		MulticastPort:  freeUDPPort(t),
		IdentityDir:    t.TempDir(),
		Logger:         testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sender.Close() })

	content := []byte("sent over pinned HTTPS")
	path := filepath.Join(t.TempDir(), "sent.txt")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	wrongTarget, err := sender.ResolveTarget(context.Background(), targetURL, strings.Repeat("0", 64), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.Send(context.Background(), wrongTarget, []string{path}, nil); err == nil {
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
		t.Fatalf("unexpected send result: %#v", result)
	}
	received, err := os.ReadFile(filepath.Join(receiveDir, "sent.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(received) != string(content) {
		t.Fatalf("received content = %q, want %q", received, content)
	}
}

func waitForHTTPS(t *testing.T, target string) {
	t.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{identity.Certificate()},
		InsecureSkipVerify: true,
	}}}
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
