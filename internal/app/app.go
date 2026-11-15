// Package app is the LocalSend composition root: it owns the register server,
// discovery, identity loading, and process lifecycle.
package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"localsend-go/internal/discovery"
	"localsend-go/internal/httpserver"
	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

const (
	maxHTTPConnections = 256
	readHeaderTimeout  = 5 * time.Second
	readTimeout        = 10 * time.Second
	writeTimeout       = 10 * time.Second
	idleTimeout        = 60 * time.Second
	maxHeaderBytes     = 16 << 10
)

// Config controls the composed application.
type Config struct {
	Alias       string
	DeviceModel string
	DeviceType  v2.DeviceType
	Protocol    v2.Protocol

	// Port is the register server port; zero lets the OS choose one.
	Port uint16

	MulticastGroup netip.Addr
	MulticastPort  uint16
	IdentityDir    string

	RegisterTimeout  time.Duration
	AnnounceInterval time.Duration
	Logger           *slog.Logger
}

// Event is a discovery event. It is an alias so UI consumers can depend on app
// without importing discovery for the event type.
type Event = discovery.Event

// App owns the HTTP server, discovery service, and their coordinated lifecycle.
type App struct {
	server    *httpserver.Server
	discovery *discovery.Service
	mux       *http.ServeMux
}

// New loads the identity, binds the register port, constructs discovery with the
// actual port, and registers the discovery routes. On error, the bound listener
// is released.
func New(cfg Config) (*App, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Protocol == "" {
		cfg.Protocol = v2.ProtocolHTTPS
	}
	if !cfg.Protocol.Valid() {
		return nil, fmt.Errorf("invalid protocol %q", cfg.Protocol)
	}

	identity, err := security.LoadOrCreateIdentity(cfg.IdentityDir)
	if err != nil {
		return nil, fmt.Errorf("load identity: %w", err)
	}

	var tlsConfig *tls.Config
	if cfg.Protocol == v2.ProtocolHTTPS {
		tlsConfig = security.ServerTLSConfig(identity)
	}

	server, err := httpserver.New(httpserver.Config{
		Port:              cfg.Port,
		TLSConfig:         tlsConfig,
		Limit:             maxHTTPConnections,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		Logger:            cfg.Logger,
	})
	if err != nil {
		return nil, err
	}
	initialized := false
	defer func() {
		if !initialized {
			_ = server.Close()
		}
	}()

	discoveryService, err := discovery.New(discovery.Config{
		Alias:            cfg.Alias,
		DeviceModel:      cfg.DeviceModel,
		DeviceType:       cfg.DeviceType,
		Protocol:         cfg.Protocol,
		Port:             server.Port(),
		MulticastGroup:   cfg.MulticastGroup,
		MulticastPort:    cfg.MulticastPort,
		Identity:         identity,
		RegisterTimeout:  cfg.RegisterTimeout,
		AnnounceInterval: cfg.AnnounceInterval,
		Logger:           cfg.Logger,
	})
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	discoveryService.RegisterRoutes(mux)

	initialized = true
	return &App{
		server:    server,
		discovery: discoveryService,
		mux:       mux,
	}, nil
}

// Run starts the HTTP server first, then discovery, and blocks until ctx is
// cancelled or either component fails. Discovery is stopped first so its event
// channel closes before the HTTP server shuts down.
func (a *App) Run(ctx context.Context) error {
	discoveryCtx, stopDiscovery := context.WithCancel(context.Background())
	serverCtx, stopServer := context.WithCancel(context.Background())
	defer stopDiscovery()
	defer stopServer()

	serverErr := make(chan error, 1)
	discoveryErr := make(chan error, 1)
	go func() { serverErr <- a.server.Serve(serverCtx, a.mux) }()
	go func() { discoveryErr <- a.discovery.Run(discoveryCtx) }()

	var runErr error
	serverDone := false
	discoveryDone := false
	select {
	case <-ctx.Done():
	case err := <-serverErr:
		serverDone = true
		if err != nil {
			runErr = fmt.Errorf("http server: %w", err)
		}
	case err := <-discoveryErr:
		discoveryDone = true
		if err != nil {
			runErr = fmt.Errorf("discovery: %w", err)
		}
	}

	stopDiscovery()
	if !discoveryDone {
		if err := <-discoveryErr; err != nil && runErr == nil {
			runErr = fmt.Errorf("discovery: %w", err)
		}
	}

	stopServer()
	if !serverDone {
		if err := <-serverErr; err != nil && runErr == nil {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}
	return runErr
}

// Events returns discovery events; the channel closes when Run returns.
func (a *App) Events() <-chan Event {
	return a.discovery.Events()
}

// Devices returns the current discovered devices.
func (a *App) Devices() []discovery.Device {
	return a.discovery.Devices()
}

// Info returns this device's announced information.
func (a *App) Info() v2.DeviceInfo {
	return a.discovery.Info()
}

// Port returns the actual register server port.
func (a *App) Port() uint16 {
	return a.server.Port()
}
