package app

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

// UIConfig is the narrow configuration the desktop UI may set. Transport,
// identity, multicast, and port defaults stay inside app.
type UIConfig struct {
	Alias           string
	ReceiveDir      string
	ReceiveApproval ReceiveApproval
	OfferTimeout    time.Duration
}

// NewUI creates an app with desktop defaults. The UI must use this entry point
// (or app commands/read models) instead of configuring protocol or transport
// internals directly.
func NewUI(cfg UIConfig) (*App, error) {
	if strings.TrimSpace(cfg.Alias) == "" {
		return nil, fmt.Errorf("alias must not be empty")
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}
	return New(Config{
		Alias:           cfg.Alias,
		DeviceType:      DeviceTypeDesktop,
		Protocol:        ProtocolHTTPS,
		Port:            0,
		MulticastGroup:  netip.MustParseAddr("224.0.0.167"),
		MulticastPort:   v2.DefaultPort,
		IdentityDir:     filepath.Join(configDir, "localsend-go"),
		ReceiveDir:      cfg.ReceiveDir,
		ReceiveApproval: cfg.ReceiveApproval,
		OfferTimeout:    cfg.OfferTimeout,
	})
}
