package discovery

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

func TestServicesDiscoverEachOtherOverMulticast(t *testing.T) {
	if testing.Short() {
		t.Skip("multicast integration test")
	}
	requireMulticastInterface(t)

	for _, test := range []struct {
		name          string
		first, second v2.Protocol
	}{
		{name: "http", first: v2.ProtocolHTTP, second: v2.ProtocolHTTP},
		{name: "https", first: v2.ProtocolHTTPS, second: v2.ProtocolHTTPS},
		{name: "mixed-http-https", first: v2.ProtocolHTTP, second: v2.ProtocolHTTPS},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			runDiscoveryPair(t, test.first, test.second)
		})
	}
}

func runDiscoveryPair(t *testing.T, firstProtocol, secondProtocol v2.Protocol) {
	t.Helper()

	group := netip.MustParseAddr("239.255.42.99")
	multicastPort := freeUDPPort(t)
	first, firstIdentity := integrationService(t, "alpha", firstProtocol, group, multicastPort)
	second, secondIdentity := integrationService(t, "beta", secondProtocol, group, multicastPort)

	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 2)
	go func() { errs <- first.Run(ctx) }()
	go func() { errs <- second.Run(ctx) }()
	stopped := false
	defer func() {
		if stopped {
			return
		}
		cancel()
		for range 2 {
			select {
			case err := <-errs:
				if err != nil {
					t.Errorf("service stopped with error: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("timed out waiting for service shutdown")
			}
		}
	}()

	firstSawSecond := waitForConfirmedPeer(t, first, "beta", 10*time.Second)
	secondSawFirst := waitForConfirmedPeer(t, second, "alpha", 10*time.Second)

	if firstSawSecond.Fingerprint != secondIdentity.Fingerprint() {
		t.Errorf("first saw fingerprint %s, want %s", firstSawSecond.Fingerprint, secondIdentity.Fingerprint())
	}
	if secondSawFirst.Fingerprint != firstIdentity.Fingerprint() {
		t.Errorf("second saw fingerprint %s, want %s", secondSawFirst.Fingerprint, firstIdentity.Fingerprint())
	}
	if address, ok := firstSawSecond.PrimaryAddress(); !ok || address.Port != second.Port() || address.Protocol != secondProtocol {
		t.Errorf("first saw address %#v, want port %d and protocol %s", address, second.Port(), secondProtocol)
	}
	if address, ok := secondSawFirst.PrimaryAddress(); !ok || address.Port != first.Port() || address.Protocol != firstProtocol {
		t.Errorf("second saw address %#v, want port %d and protocol %s", address, first.Port(), firstProtocol)
	}

	cancel()
	for range 2 {
		select {
		case err := <-errs:
			if err != nil {
				t.Errorf("service stopped with error: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("timed out waiting for service shutdown")
		}
	}
	stopped = true
}

func integrationService(t *testing.T, alias string, protocol v2.Protocol, group netip.Addr, multicastPort uint16) (*Service, *security.Identity) {
	t.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{
		Alias:          alias,
		DeviceType:     v2.DeviceHeadless,
		Protocol:       protocol,
		HTTPPort:       0,
		MulticastGroup: group,
		MulticastPort:  multicastPort,
		Identity:       identity,
		Logger:         testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, identity
}

func waitForConfirmedPeer(t *testing.T, service *Service, alias string, timeout time.Duration) Device {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case event, ok := <-service.Events():
			if !ok {
				t.Fatalf("event stream closed while waiting for %q", alias)
			}
			if event.Device.Alias == alias && event.Device.Confirmed {
				return event.Device
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; devices: %#v", alias, service.Devices())
		}
	}
}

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
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagMulticast != 0 && hasIPv4Address(iface) {
			return
		}
	}
	t.Skip("no multicast-capable IPv4 interface")
}
