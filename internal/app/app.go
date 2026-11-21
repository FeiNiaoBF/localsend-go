// Package app is the LocalSend composition root: it owns the HTTP server,
// discovery, receive transfer, identity loading, and process lifecycle.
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
	"localsend-go/internal/transfer"
)

// Body deadlines are per handler: discovery bounds register bodies, and the
// upload handler bounds idle time. A global ReadTimeout would cut long uploads.
const (
	maxHTTPConnections = 256
	readHeaderTimeout  = 5 * time.Second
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

	// ReceiveDir enables the upload API. Empty disables receiving. Files are
	// published into this directory after size and checksum verification.
	ReceiveDir string

	// AcceptTransfers grants every prepare-upload request. When false, the
	// upload API answers 403.
	AcceptTransfers bool

	RegisterTimeout  time.Duration
	AnnounceInterval time.Duration
	Logger           *slog.Logger
}

// Event and Device are aliases so consumers can use app without importing
// discovery for the read model.
type (
	Event          = discovery.Event
	Device         = discovery.Device
	Target         = transfer.Target
	Address        = transfer.Address
	SendEvent      = transfer.SendEvent
	SendResult     = transfer.SendResult
	SendState      = transfer.SendState
	ReceiveEvent   = transfer.ReceiveEvent
	ReceiveFile    = transfer.ReceiveFile
	ReceiveSession = transfer.ReceiveSession
	ReceiveState   = transfer.ReceiveState
)

const (
	SendPreparing = transfer.SendPreparing
	SendUploading = transfer.SendUploading
	SendFileDone  = transfer.SendFileDone
	SendCompleted = transfer.SendCompleted
	SendCancelled = transfer.SendCancelled
	SendFailed    = transfer.SendFailed

	ReceiveAccepted     = transfer.ReceiveAccepted
	ReceiveFileStarted  = transfer.ReceiveFileStarted
	ReceiveFileProgress = transfer.ReceiveFileProgress
	ReceiveFileDone     = transfer.ReceiveFileDone
	ReceiveFailed       = transfer.ReceiveFailed
	ReceiveSessionDone  = transfer.ReceiveSessionDone
	ReceiveCancelled    = transfer.ReceiveCancelled

	ReceiveFileStatePending   = transfer.ReceiveFileStatePending
	ReceiveFileStateUploading = transfer.ReceiveFileStateUploading
	ReceiveFileStateDone      = transfer.ReceiveFileStateDone
	ReceiveFileStateFailed    = transfer.ReceiveFileStateFailed
)

// disabledReceiveEvents is closed so consumers can select on it without
// special-casing a nil channel when receiving is disabled.
var disabledReceiveEvents = func() <-chan ReceiveEvent {
	ch := make(chan ReceiveEvent)
	close(ch)
	return ch
}()

// App owns the HTTP server, discovery, receive transfer, and their coordinated
// lifecycle.
type App struct {
	server    *httpserver.Server
	discovery *discovery.Service
	transfer  *transfer.Service
	identity  *security.Identity
	log       *slog.Logger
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
	if cfg.AcceptTransfers && cfg.ReceiveDir == "" {
		return nil, fmt.Errorf("accept transfers requires a receive directory")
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

	var transferService *transfer.Service
	if cfg.ReceiveDir != "" {
		transferService, err = transfer.New(transfer.Config{
			ReceiveDir: cfg.ReceiveDir,
			Accept:     cfg.AcceptTransfers,
			Logger:     cfg.Logger,
		})
		if err != nil {
			return nil, fmt.Errorf("configure transfer: %w", err)
		}
		transferService.RegisterRoutes(mux)
	}

	initialized = true
	return &App{
		server:    server,
		discovery: discoveryService,
		transfer:  transferService,
		identity:  identity,
		log:       cfg.Logger,
		mux:       mux,
	}, nil
}

// Run starts the HTTP server, discovery, and receive transfer, and blocks until
// ctx is cancelled or a component fails. Shutdown waits for discovery, then
// transfer, then the HTTP server so incomplete files are cleaned before the
// listener stops.
func (a *App) Run(ctx context.Context) error {
	discoveryCtx, stopDiscovery := context.WithCancel(ctx)
	serverCtx, stopServer := context.WithCancel(ctx)
	var transferCtx context.Context
	var stopTransfer context.CancelFunc
	if a.transfer != nil {
		transferCtx, stopTransfer = context.WithCancel(ctx)
	}
	defer func() {
		if stopTransfer != nil {
			stopTransfer()
		}
	}()
	defer stopDiscovery()
	defer stopServer()

	serverErr := make(chan error, 1)
	discoveryErr := make(chan error, 1)
	var transferErr chan error
	if a.transfer != nil {
		transferErr = make(chan error, 1)
	}

	go func() { serverErr <- a.server.Serve(serverCtx, a.mux) }()
	go func() { discoveryErr <- a.discovery.Run(discoveryCtx) }()
	if a.transfer != nil {
		go func() { transferErr <- a.transfer.Run(transferCtx) }()
	}

	var runErr error
	serverDone, discoveryDone, transferDone := false, false, false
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
	case err := <-transferErr:
		transferDone = true
		if err != nil {
			runErr = fmt.Errorf("transfer: %w", err)
		}
	}

	stopDiscovery()
	if !discoveryDone {
		if err := <-discoveryErr; err != nil && runErr == nil {
			runErr = fmt.Errorf("discovery: %w", err)
		}
	}
	if stopTransfer != nil {
		stopTransfer()
		if !transferDone {
			if err := <-transferErr; err != nil && runErr == nil {
				runErr = fmt.Errorf("transfer: %w", err)
			}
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

// Close releases the listener and receive sessions when Run will not be called.
// It must not be called while Run is active.
func (a *App) Close() error {
	if a.transfer != nil {
		a.transfer.Close()
	}
	return a.server.Close()
}

// Send uploads paths to a resolved target. Events are delivered synchronously
// from the goroutine calling Send.
func (a *App) Send(ctx context.Context, target Target, paths []string, onEvent func(SendEvent)) (SendResult, error) {
	sender, err := transfer.NewSender(a.identity, a.Info(), a.log)
	if err != nil {
		return SendResult{}, err
	}
	return sender.Send(ctx, target, paths, onEvent)
}

// Events returns discovery events; the channel closes when Run returns.
func (a *App) Events() <-chan Event {
	return a.discovery.Events()
}

// Devices returns the current discovered devices.
func (a *App) Devices() []Device {
	return a.discovery.Devices()
}

// ReceiveEvents returns receive-side events. When receiving is disabled it
// returns an already closed channel, so a select receives immediately instead
// of blocking forever.
func (a *App) ReceiveEvents() <-chan ReceiveEvent {
	if a.transfer == nil {
		return disabledReceiveEvents
	}
	return a.transfer.ReceiveEvents()
}

// Sessions returns receive sessions, including recently completed sessions
// until their TTL expires. It returns an empty slice when receiving is
// disabled.
func (a *App) Sessions() []ReceiveSession {
	if a.transfer == nil {
		return []ReceiveSession{}
	}
	return a.transfer.Sessions()
}

// Info returns this device's announced information.
func (a *App) Info() v2.DeviceInfo {
	return a.discovery.Info()
}

// Port returns the actual register server port.
func (a *App) Port() uint16 {
	return a.server.Port()
}
