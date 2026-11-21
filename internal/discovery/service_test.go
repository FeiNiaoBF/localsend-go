package discovery

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func testService(t *testing.T, protocol v2.Protocol) *Service {
	t.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{
		Alias:          "test-device",
		DeviceType:     v2.DeviceHeadless,
		Protocol:       protocol,
		Port:           12345,
		Identity:       identity,
		Logger:         testLogger(),
		MulticastGroup: netip.MustParseAddr("224.0.0.167"),
		MulticastPort:  53317,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func testMux(service *Service) *http.ServeMux {
	mux := http.NewServeMux()
	service.RegisterRoutes(mux)
	return mux
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1}))
}

func TestRegisterHandlerRecordsPeer(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	peer := v2.DeviceInfo{
		Alias:       "peer",
		Version:     "2.2",
		DeviceModel: "Windows",
		DeviceType:  v2.DeviceDesktop,
		Fingerprint: "peer-fingerprint",
		Port:        9999,
		Protocol:    v2.ProtocolHTTP,
		Download:    true,
	}
	body, err := json.Marshal(peer)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, v2.RegisterPath, bytes.NewReader(body))
	request.RemoteAddr = "192.168.1.50:40000"
	testMux(service).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response v2.RegisterResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Fingerprint != service.Info().Fingerprint {
		t.Errorf("response fingerprint = %s, want %s", response.Fingerprint, service.Info().Fingerprint)
	}

	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(devices))
	}
	device := devices[0]
	if device.Fingerprint != peer.Fingerprint || !device.Confirmed {
		t.Errorf("unexpected device: %#v", device)
	}
	if len(device.Addresses) != 1 || device.Addresses[0].IP.String() != "192.168.1.50" || device.Addresses[0].Port != 9999 {
		t.Errorf("unexpected addresses: %#v", device.Addresses)
	}

	select {
	case event := <-service.Events():
		if event.Device.Fingerprint != peer.Fingerprint || !event.New {
			t.Errorf("unexpected event: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no event emitted")
	}
}

func TestExpireDevicesRemovesAndEmits(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	service.cfg.DeviceTTL = time.Minute
	base := time.Unix(1000, 0)
	service.upsert(Device{
		Alias:       "peer",
		Fingerprint: "peer-fingerprint",
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.50"),
			Port:     9999,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: base,
	})
	select {
	case <-service.Events():
	case <-time.After(time.Second):
		t.Fatal("no discovery event emitted")
	}
	service.expireDevices(base.Add(2 * time.Minute))
	if len(service.Devices()) != 0 {
		t.Fatalf("devices remain after expiry: %#v", service.Devices())
	}
	select {
	case event := <-service.Events():
		if !event.Removed || event.Device.Fingerprint != "peer-fingerprint" {
			t.Fatalf("unexpected expiry event: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no expiry event emitted")
	}
}

func TestRegisterHandlerAcceptsHTTPSPeerOverHTTPTransport(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	peer := v2.DeviceInfo{
		Alias:       "peer",
		Version:     "2.2",
		Fingerprint: "peer-fingerprint",
		Port:        9999,
		Protocol:    v2.ProtocolHTTPS,
	}
	body, _ := json.Marshal(peer)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, v2.RegisterPath, bytes.NewReader(body))
	testMux(service).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(devices))
	}
	if address, ok := devices[0].PrimaryAddress(); !ok || address.Protocol != v2.ProtocolHTTPS {
		t.Errorf("address = %#v, want peer protocol https", address)
	}
	if devices[0].FingerprintVerified {
		t.Fatal("HTTP register claimed a verified fingerprint")
	}
}

func TestHTTPSRegisterHandlerAcceptsHTTPPeerProtocol(t *testing.T) {
	service := testService(t, v2.ProtocolHTTPS)
	peerIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(testMux(service))
	server.TLS = security.ServerTLSConfig(service.cfg.Identity)
	server.StartTLS()
	defer server.Close()

	peer := v2.DeviceInfo{
		Alias:       "http-peer",
		Version:     "2.2",
		Fingerprint: peerIdentity.Fingerprint(),
		Port:        9999,
		Protocol:    v2.ProtocolHTTP,
	}
	body, _ := json.Marshal(peer)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{peerIdentity.Certificate()},
		InsecureSkipVerify: true,
	}}}
	response, err := client.Post(server.URL+v2.RegisterPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}

	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(devices))
	}
	if devices[0].Fingerprint != peerIdentity.Fingerprint() {
		t.Errorf("fingerprint = %s, want certificate fingerprint %s", devices[0].Fingerprint, peerIdentity.Fingerprint())
	}
	if !devices[0].FingerprintVerified {
		t.Fatal("HTTPS register did not mark the fingerprint as verified")
	}
	if address, ok := devices[0].PrimaryAddress(); !ok || address.Protocol != v2.ProtocolHTTP {
		t.Errorf("address = %#v, want peer protocol http", address)
	}
}

func TestRegisterHandlerRejectsOversizedBody(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, v2.RegisterPath, bytes.NewReader(make([]byte, maxRegisterBodySize+1)))
	testMux(service).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", recorder.Code)
	}
}

func TestRegisterHandlerIgnoresOwnFingerprint(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	peer := v2.DeviceInfo{
		Alias:       "myself",
		Version:     "2.2",
		Fingerprint: service.Info().Fingerprint,
		Port:        9999,
		Protocol:    v2.ProtocolHTTP,
	}
	body, _ := json.Marshal(peer)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, v2.RegisterPath, bytes.NewReader(body))
	testMux(service).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if len(service.Devices()) != 0 {
		t.Fatal("own fingerprint was recorded")
	}
}

func TestHTTPSRegisterHandlerUsesClientCertificateFingerprint(t *testing.T) {
	service := testService(t, v2.ProtocolHTTPS)
	peerIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(testMux(service))
	server.TLS = security.ServerTLSConfig(service.cfg.Identity)
	server.StartTLS()
	defer server.Close()

	peer := v2.DeviceInfo{
		Alias:       "tls-peer",
		Version:     "2.2",
		Fingerprint: peerIdentity.Fingerprint(),
		Port:        9999,
		Protocol:    v2.ProtocolHTTPS,
	}
	body, _ := json.Marshal(peer)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{peerIdentity.Certificate()},
		InsecureSkipVerify: true,
	}}}
	response, err := client.Post(server.URL+v2.RegisterPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}

	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(devices))
	}
	if devices[0].Fingerprint != peerIdentity.Fingerprint() {
		t.Errorf("fingerprint = %s, want certificate fingerprint %s", devices[0].Fingerprint, peerIdentity.Fingerprint())
	}
	if !devices[0].FingerprintVerified {
		t.Fatal("HTTPS register did not mark the fingerprint as verified")
	}
}

func TestHTTPSRegisterHandlerIgnoresSpoofedFingerprint(t *testing.T) {
	service := testService(t, v2.ProtocolHTTPS)
	peerIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(testMux(service))
	server.TLS = security.ServerTLSConfig(service.cfg.Identity)
	server.StartTLS()
	defer server.Close()

	peer := v2.DeviceInfo{
		Alias:       "spoofed",
		Version:     "2.2",
		Fingerprint: "claimed-but-wrong",
		Port:        9999,
		Protocol:    v2.ProtocolHTTPS,
	}
	body, _ := json.Marshal(peer)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{peerIdentity.Certificate()},
		InsecureSkipVerify: true,
	}}}
	response, err := client.Post(server.URL+v2.RegisterPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if len(service.Devices()) != 0 {
		t.Fatal("spoofed fingerprint was recorded")
	}
}

func TestHandleDatagramRecordsFallbackAsUnconfirmed(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	message := v2.Announcement{
		DeviceInfo: v2.DeviceInfo{
			Alias:       "fallback-peer",
			Version:     "2.2",
			DeviceType:  v2.DeviceDesktop,
			Fingerprint: "fallback-fingerprint",
			Port:        9999,
			Protocol:    v2.ProtocolHTTP,
		},
		Announce: false,
	}
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	source := &net.UDPAddr{IP: net.ParseIP("192.168.1.60"), Port: 53317}
	service.handleDatagram(context.Background(), data, source)

	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(devices))
	}
	device := devices[0]
	if device.Confirmed {
		t.Error("UDP fallback was marked as confirmed")
	}
	if len(device.Addresses) != 1 || device.Addresses[0].Port != 9999 {
		t.Errorf("unexpected addresses: %#v", device.Addresses)
	}
}

func TestRegisterDeviceOverHTTPSPinsServerCertificate(t *testing.T) {
	service := testService(t, v2.ProtocolHTTPS)
	peer := v2.RegisterResponse{
		Alias:       "https-peer",
		Version:     "2.2",
		Fingerprint: "this-value-is-not-trusted",
		Download:    true,
	}

	var sawClientCertificate bool
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawClientCertificate = r.TLS != nil && len(r.TLS.PeerCertificates) > 0
		var requestInfo v2.DeviceInfo
		if err := json.NewDecoder(r.Body).Decode(&requestInfo); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if requestInfo.Fingerprint != service.Info().Fingerprint {
			t.Errorf("request fingerprint = %s, want %s", requestInfo.Fingerprint, service.Info().Fingerprint)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(peer)
	}))
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	defer server.Close()

	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	device, err := service.registerDevice(context.Background(), Address{
		IP:       netip.MustParseAddr("127.0.0.1"),
		Port:     port,
		Protocol: v2.ProtocolHTTPS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawClientCertificate {
		t.Error("register request did not present a client certificate")
	}
	expectedFingerprint := security.Fingerprint(server.Certificate().Raw)
	if device.Fingerprint != expectedFingerprint {
		t.Errorf("fingerprint = %s, want server certificate fingerprint %s", device.Fingerprint, expectedFingerprint)
	}
	if !device.FingerprintVerified {
		t.Fatal("HTTPS register response did not mark the fingerprint as verified")
	}
	if device.Alias != peer.Alias || !device.Download || !device.Confirmed {
		t.Errorf("unexpected device: %#v", device)
	}
}

func TestRegisterDeviceOverHTTPUsesResponseFingerprint(t *testing.T) {
	service := testService(t, v2.ProtocolHTTP)
	peer := v2.RegisterResponse{
		Alias:       "http-peer",
		Version:     "2.2",
		Fingerprint: "peer-fingerprint",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(peer)
	}))
	defer server.Close()

	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	device, err := service.registerDevice(context.Background(), Address{
		IP:       netip.MustParseAddr("127.0.0.1"),
		Port:     port,
		Protocol: v2.ProtocolHTTP,
	})
	if err != nil {
		t.Fatal(err)
	}
	if device.Fingerprint != peer.Fingerprint {
		t.Errorf("fingerprint = %s, want %s", device.Fingerprint, peer.Fingerprint)
	}
	if device.FingerprintVerified {
		t.Fatal("HTTP register response marked the fingerprint as TLS-verified")
	}
}
