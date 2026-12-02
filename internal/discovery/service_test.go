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

func TestRegisterHandlerRecordsPeer(t *testing.T) {
	tests := []struct {
		name         string
		peer         v2.DeviceInfo
		remote       string
		wantIP       string
		wantDevices  int
		wantProtocol v2.Protocol
		wantVerified bool
	}{
		{
			name: "http peer",
			peer: v2.DeviceInfo{
				Alias:       "peer",
				Version:     "2.2",
				DeviceModel: "Windows",
				DeviceType:  v2.DeviceDesktop,
				Fingerprint: "peer-fingerprint",
				Port:        9999,
				Protocol:    v2.ProtocolHTTP,
				Download:    true,
			},
			remote:       "192.168.1.50:40000",
			wantIP:       "192.168.1.50",
			wantDevices:  1,
			wantProtocol: v2.ProtocolHTTP,
		},
		{
			name: "https claim over plain http stays unverified",
			peer: v2.DeviceInfo{
				Alias:       "peer",
				Version:     "2.2",
				Fingerprint: "peer-fingerprint",
				Port:        9999,
				Protocol:    v2.ProtocolHTTPS,
			},
			remote:       "192.168.1.51:40000",
			wantIP:       "192.168.1.51",
			wantDevices:  1,
			wantProtocol: v2.ProtocolHTTPS,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newTestService(t, v2.ProtocolHTTP)
			response := postRegister(t, service, test.peer, test.remote, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			var body v2.RegisterResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Fingerprint != service.Info().Fingerprint {
				t.Errorf("response fingerprint = %s, want %s", body.Fingerprint, service.Info().Fingerprint)
			}

			devices := service.Devices()
			if len(devices) != test.wantDevices {
				t.Fatalf("devices = %#v", devices)
			}
			device := devices[0]
			if device.Fingerprint != test.peer.Fingerprint || !device.Confirmed || device.FingerprintVerified != test.wantVerified {
				t.Errorf("device = %#v", device)
			}
			if len(device.Addresses) != 1 {
				t.Fatalf("addresses = %#v", device.Addresses)
			}
			address := device.Addresses[0]
			if address.IP.String() != test.wantIP || address.Port != test.peer.Port || address.Protocol != test.wantProtocol {
				t.Errorf("address = %#v", address)
			}
			select {
			case event := <-service.Events():
				if !event.New || event.Device.Fingerprint != test.peer.Fingerprint {
					t.Errorf("event = %#v", event)
				}
			case <-time.After(time.Second):
				t.Fatal("no discovery event")
			}
		})
	}
}

func TestRegisterHandlerIgnoresOwnAndInvalidInput(t *testing.T) {
	t.Run("own fingerprint", func(t *testing.T) {
		service := newTestService(t, v2.ProtocolHTTP)
		peer := v2.DeviceInfo{
			Alias:       "myself",
			Version:     "2.2",
			Fingerprint: service.Info().Fingerprint,
			Port:        9999,
			Protocol:    v2.ProtocolHTTP,
		}
		response := postRegister(t, service, peer, "192.168.1.50:40000", nil)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.Code)
		}
		if len(service.Devices()) != 0 {
			t.Fatal("own fingerprint was recorded")
		}
	})

	t.Run("invalid body", func(t *testing.T) {
		service := newTestService(t, v2.ProtocolHTTP)
		response := postRegister(t, service, v2.DeviceInfo{}, "192.168.1.50:40000", []byte("not-json"))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", response.Code)
		}
	})

	t.Run("oversized body", func(t *testing.T) {
		service := newTestService(t, v2.ProtocolHTTP)
		response := postRegister(t, service, v2.DeviceInfo{}, "192.168.1.50:40000", make([]byte, maxRegisterBodySize+1))
		if response.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", response.Code)
		}
	})
}

func TestRegisterHandlerOverTLS(t *testing.T) {
	tests := []struct {
		name            string
		claimed         string
		protocol        v2.Protocol
		wantDevices     int
		wantFingerprint string
		wantVerified    bool
	}{
		{
			name:            "matching certificate fingerprint",
			claimed:         "",
			protocol:        v2.ProtocolHTTPS,
			wantDevices:     1,
			wantFingerprint: "certificate",
			wantVerified:    true,
		},
		{
			name:            "spoofed body fingerprint is not stored",
			claimed:         "claimed-but-wrong",
			protocol:        v2.ProtocolHTTPS,
			wantDevices:     0,
			wantFingerprint: "",
		},
		{
			name:            "http protocol peer is still certificate verified",
			claimed:         "",
			protocol:        v2.ProtocolHTTP,
			wantDevices:     1,
			wantFingerprint: "certificate",
			wantVerified:    true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newTestService(t, v2.ProtocolHTTPS)
			peerIdentity, err := security.GenerateIdentity()
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewUnstartedServer(testMux(service))
			server.TLS = security.ServerTLSConfig(service.cfg.Identity)
			server.StartTLS()
			defer server.Close()

			claimed := test.claimed
			if claimed == "" {
				claimed = peerIdentity.Fingerprint()
			}
			peer := v2.DeviceInfo{
				Alias:       "tls-peer",
				Version:     "2.2",
				Fingerprint: claimed,
				Port:        9999,
				Protocol:    test.protocol,
			}
			body, err := json.Marshal(peer)
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
				Certificates:       []tls.Certificate{peerIdentity.Certificate()},
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: true,
			}}}
			defer client.CloseIdleConnections()

			response, err := client.Post(server.URL+v2.RegisterPath, "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", response.StatusCode)
			}

			devices := service.Devices()
			if len(devices) != test.wantDevices {
				t.Fatalf("devices = %#v", devices)
			}
			if test.wantDevices == 0 {
				return
			}
			device := devices[0]
			wantFingerprint := test.wantFingerprint
			if wantFingerprint == "certificate" {
				wantFingerprint = peerIdentity.Fingerprint()
			}
			if device.Fingerprint != wantFingerprint || device.FingerprintVerified != test.wantVerified {
				t.Errorf("device = %#v", device)
			}
			if len(device.Addresses) != 1 || device.Addresses[0].Protocol != test.protocol {
				t.Errorf("addresses = %#v, want protocol %s", device.Addresses, test.protocol)
			}
		})
	}
}

func TestAnnouncementFallbackIsUnconfirmed(t *testing.T) {
	service := newTestService(t, v2.ProtocolHTTP)
	message := v2.Announcement{
		DeviceInfo: v2.DeviceInfo{
			Alias:       "fallback-peer",
			Version:     "2.2",
			DeviceType:  v2.DeviceDesktop,
			Fingerprint: "fallback-fingerprint",
			Port:        9999,
			Protocol:    v2.ProtocolHTTP,
		},
	}
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	service.handleDatagram(context.Background(), data, &net.UDPAddr{IP: net.ParseIP("192.168.1.60"), Port: 53317})

	devices := service.Devices()
	if len(devices) != 1 {
		t.Fatalf("devices = %#v", devices)
	}
	device := devices[0]
	if device.Confirmed || device.FingerprintVerified {
		t.Errorf("fallback was marked confirmed: %#v", device)
	}
	if len(device.Addresses) != 1 || device.Addresses[0].Port != 9999 {
		t.Errorf("addresses = %#v, want announced port", device.Addresses)
	}
}

func TestExpireDevicesEmitsRemoved(t *testing.T) {
	service := newTestService(t, v2.ProtocolHTTP)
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
	case event := <-service.Events():
		if event.New != true {
			t.Fatalf("unexpected discovery event: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no discovery event")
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
		t.Fatal("no expiry event")
	}
}

func TestNewValidatesConfig(t *testing.T) {
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "empty alias",
			cfg:  Config{Identity: identity, Port: 53317},
		},
		{
			name: "invalid device type",
			cfg:  Config{Alias: "device", DeviceType: "fridge", Identity: identity, Port: 53317},
		},
		{
			name: "invalid protocol",
			cfg:  Config{Alias: "device", Protocol: "ftp", Identity: identity, Port: 53317},
		},
		{
			name: "missing identity",
			cfg:  Config{Alias: "device", Port: 53317},
		},
		{
			name: "zero port",
			cfg:  Config{Alias: "device", Identity: identity},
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

func newTestService(t *testing.T, protocol v2.Protocol) *Service {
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

func postRegister(t *testing.T, service *Service, peer v2.DeviceInfo, remote string, raw []byte) *httptest.ResponseRecorder {
	t.Helper()
	if raw == nil {
		var err error
		raw, err = json.Marshal(peer)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(http.MethodPost, v2.RegisterPath, bytes.NewReader(raw))
	request.RemoteAddr = remote
	recorder := httptest.NewRecorder()
	testMux(service).ServeHTTP(recorder, request)
	return recorder
}
