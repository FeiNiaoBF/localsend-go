package app

import (
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

// Every field of UIConfig has to reach the full configuration; the desktop
// has no other way to ask for repeated announcements, which is also what
// starts expiry of devices that stopped answering.
func TestUIAppConfigForwardsEveryField(t *testing.T) {
	cfg := UIConfig{
		Alias:            "This-PC",
		ReceiveDir:       `C:\recv`,
		ReceiveApproval:  ReceiveApprovalAsk,
		OfferTimeout:     45 * time.Second,
		AnnounceInterval: 30 * time.Second,
	}
	got := uiAppConfig(cfg, `C:\identity`)
	if got.Alias != cfg.Alias || got.ReceiveDir != cfg.ReceiveDir ||
		got.ReceiveApproval != cfg.ReceiveApproval || got.OfferTimeout != cfg.OfferTimeout ||
		got.AnnounceInterval != cfg.AnnounceInterval {
		t.Errorf("uiAppConfig dropped a UIConfig field: %+v", got)
	}
	if got.DeviceType != DeviceTypeDesktop || got.Protocol != ProtocolHTTPS ||
		got.IdentityDir != `C:\identity` || got.MulticastPort != v2.DefaultPort ||
		got.MulticastGroup.String() != "224.0.0.167" {
		t.Errorf("uiAppConfig changed a desktop default: %+v", got)
	}
}

// The desktop's refresh control asks for one announcement now; the App must
// pass that through to discovery and report failure while discovery is not
// running instead of pretending it was sent.
func TestAppAnnounceForwardsToDiscovery(t *testing.T) {
	requireMulticastInterface(t)
	application := newTestApp(t, "announcer", v2.ProtocolHTTP, testMulticastGroup, freeUDPPort(t))
	if err := application.Announce(); err == nil {
		t.Error("Announce() before Run returned nil, want a not-running error")
	}

	startApp(t, application)
	// Run starts the HTTP server and discovery in parallel, so the HTTP check
	// inside startApp can pass before discovery has opened its socket.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := application.Announce()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Announce() after Run kept failing: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
