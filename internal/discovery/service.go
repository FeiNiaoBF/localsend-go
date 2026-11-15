package discovery

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	v2 "localsend-go/internal/protocol/v2"

	"golang.org/x/net/netutil"
)

// Resource budgets, not protocol rules. They bound memory (datagram and body
// size), outbound concurrency, redundant register traffic (per-device cooldown),
// and event loss (channel capacity).
const (
	maxDatagramSize             = 65535
	maxRegisterBodySize         = 64 << 10
	maxRegisterConcurrency      = 8
	registerCooldown            = 2 * time.Second
	registerCooldownRetention   = 10 * time.Minute
	maxRegisterCooldownEntries  = 4096
	maxConsecutiveReceiveErrors = 10
	maxHTTPConnections          = 256
	eventChannelCapacity        = 64
)

// Config controls one discovery service.
type Config struct {
	Alias       string
	DeviceModel string
	DeviceType  v2.DeviceType

	// Protocol is the scheme of this device's HTTP server.
	Protocol v2.Protocol

	// HTTPPort is the register server port. Zero lets the OS choose one.
	HTTPPort uint16

	// MulticastGroup and MulticastPort default to 224.0.0.167:53317.
	MulticastGroup netip.Addr
	MulticastPort  uint16

	// Identity is the self-signed TLS identity. It is required even in HTTP
	// mode because register requests to HTTPS peers present it as a client
	// certificate.
	Identity *Identity

	// RegisterTimeout bounds each outgoing register request.
	RegisterTimeout time.Duration

	// AnnounceInterval, when positive, repeats the announcement burst.
	// Zero announces once at startup.
	AnnounceInterval time.Duration

	Logger *slog.Logger
}

// Event reports a newly discovered or updated device.
type Event struct {
	Device Device
	New    bool
}

// Service discovers LocalSend peers over UDP multicast and answers register
// requests over HTTP(S).
//
// Fields are best read by who writes them. New fixes cfg, log, info, store,
// events, register, and httpClient. Run writes httpServer and the three payload
// slices once, before any worker starts. mcast and port are published through
// atomics. Everything else is mutated under a lock: inflight and lastRegister
// under inflightMu, eventsClosed under emitMu, the device map under Store.mu.
//
// The fields written once in Run have neither a lock nor an atomic; their
// visibility relies on the happens-before edge of the go statements that start
// the workers. That covers only goroutines this package starts. Info and
// Announce can also be called from outside while Run is initializing, which is
// a real race the API does not rule out.
type Service struct {
	cfg   Config
	log   *slog.Logger
	info  v2.DeviceInfo
	store *Store

	events       chan Event
	emitMu       sync.Mutex
	eventsClosed bool

	httpClient *http.Client
	mcast      atomic.Pointer[multicastTransport]
	httpServer *http.Server
	port       atomic.Uint32

	wg           sync.WaitGroup
	register     chan struct{}
	inflightMu   sync.Mutex
	inflight     map[string]struct{}
	lastRegister map[string]time.Time

	announcementPayload []byte
	fallbackPayload     []byte
	registerPayload     []byte
}

// New validates cfg and prepares a discovery service. Call Run to start it.
func New(cfg Config) (*Service, error) {
	// The last gate between configuration text and a runnable service: fill
	// defaults, check enums, reject missing required fields. Nothing below
	// re-checks them.
	if strings.TrimSpace(cfg.Alias) == "" {
		return nil, fmt.Errorf("alias must not be empty")
	}
	if len(cfg.Alias) > 256 {
		return nil, fmt.Errorf("alias must be at most 256 bytes")
	}
	if cfg.DeviceType == "" {
		cfg.DeviceType = v2.DeviceHeadless
	}
	if !cfg.DeviceType.Valid() {
		return nil, fmt.Errorf("invalid deviceType %q", cfg.DeviceType)
	}
	if cfg.Protocol == "" {
		cfg.Protocol = v2.ProtocolHTTPS
	}
	if !cfg.Protocol.Valid() {
		return nil, fmt.Errorf("invalid protocol %q", cfg.Protocol)
	}
	if !cfg.MulticastGroup.IsValid() {
		cfg.MulticastGroup = netip.MustParseAddr("224.0.0.167")
	}
	if cfg.MulticastPort == 0 {
		cfg.MulticastPort = v2.DefaultPort
	}
	if cfg.Identity == nil {
		return nil, fmt.Errorf("identity is required")
	}
	if cfg.RegisterTimeout <= 0 {
		cfg.RegisterTimeout = 2 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	info := v2.DeviceInfo{
		Alias:       cfg.Alias,
		Version:     v2.Version,
		DeviceModel: cfg.DeviceModel,
		DeviceType:  cfg.DeviceType,
		Fingerprint: cfg.Identity.Fingerprint(),
		Port:        cfg.HTTPPort,
		Protocol:    cfg.Protocol,
		Download:    false,
	}

	service := &Service{
		cfg:          cfg,
		log:          cfg.Logger,
		info:         info,
		store:        NewStore(defaultMaxDevices),
		events:       make(chan Event, eventChannelCapacity),
		register:     make(chan struct{}, maxRegisterConcurrency),
		inflight:     make(map[string]struct{}),
		lastRegister: make(map[string]time.Time),
		httpClient:   newRegisterClient(cfg.Identity),
	}
	// HTTPPort may be zero so the OS can choose, but DeviceInfo.Validate rejects
	// a zero port. Validate a copy with a placeholder; Run replaces it with the
	// real port once the listener is bound.
	validationInfo := info
	if validationInfo.Port == 0 {
		validationInfo.Port = 1 // the real port is assigned by Run
	}
	if err := validationInfo.Validate(); err != nil {
		return nil, fmt.Errorf("invalid own device info: %w", err)
	}
	return service, nil
}

// Run starts the register server, joins the multicast group, announces this
// device, and blocks until ctx is cancelled or a listener fails.
//
// Initialization order is load-bearing. Bind TCP first: when cfg.HTTPPort is
// zero, only the bind reveals the port. Then fill that port into DeviceInfo,
// because announcements and register requests carry it. Then join the multicast
// group, because ReadFrom is meaningless before that. Then encode the payloads,
// which embed the port. Then publish the transport, the point where Announce
// starts working. Then build the HTTP server. Finally start the workers,
// serving first because a peer may register us immediately.
func (s *Service) Run(ctx context.Context) (runErr error) {
	// Deferred from the first line so every return path closes the event
	// channel; otherwise the CLI would block forever on <-printerDone.
	defer s.closeEvents()

	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", s.cfg.HTTPPort))
	if err != nil {
		return fmt.Errorf("listen on TCP port %d: %w", s.cfg.HTTPPort, err)
	}
	actualPort := uint16(listener.Addr().(*net.TCPAddr).Port)
	s.port.Store(uint32(actualPort)) // readable via Port from any goroutine
	s.info.Port = actualPort         // written once, before any worker starts
	if err := s.info.Validate(); err != nil {
		_ = listener.Close()
		return fmt.Errorf("invalid own device info: %w", err)
	}

	mcast, err := openMulticast(s.cfg.MulticastPort, s.cfg.MulticastGroup, s.log)
	if err != nil {
		_ = listener.Close()
		return err
	}
	if err := s.buildPayloads(); err != nil {
		_ = mcast.Close()
		_ = listener.Close()
		return err
	}
	// Publishing the transport is the initialized boundary: before it Announce
	// must fail; after it every worker loads the same socket.
	s.mcast.Store(mcast)

	// Every value matters: net/http treats zero as "no limit". ReadHeaderTimeout
	// also caps the TLS handshake, so a half-open connection lasts five seconds.
	s.httpServer = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,  // slow-header clients
		ReadTimeout:       10 * time.Second, // slow request bodies
		WriteTimeout:      10 * time.Second, // clients that stop reading
		IdleTimeout:       60 * time.Second, // idle keep-alive connections
		MaxHeaderBytes:    16 << 10,         // oversized headers
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Capacity one with a single writer, so the send can never block. An
	// unbuffered channel would deadlock this goroutine once Run has already left
	// the select through ctx.Done, and wg.Wait would hang with it.
	serveErr := make(chan error, 1)
	udpErr := make(chan error, 1)

	s.wg.Add(1)
	go func() {
		// Add runs before the goroutine: once the counter could reach zero, a
		// positive delta must not race with Wait.
		defer s.wg.Done()

		// Limit raw TCP accepts, then wrap with TLS: Serve must still receive
		// *tls.Conn so net/http populates r.TLS. Wrapping the TLS listener with
		// the limiter would hide that type and skip TLS handling.
		var tlsConfig *tls.Config
		if s.cfg.Protocol == v2.ProtocolHTTPS {
			tlsConfig = s.serverTLSConfig()
		}
		serveListener := wrapServeListener(listener, s.cfg.Protocol, tlsConfig, maxHTTPConnections)

		// Serve runs one goroutine per connection, never returns nil, and closes
		// the listener before returning. ErrServerClosed means Shutdown or Close
		// was called: normal shutdown, not a failure.
		err := s.httpServer.Serve(serveListener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	// runCtx, not ctx: teardown cancels it so the loops exit at their next
	// check. A read already blocked in ReadFrom ignores cancellation, hence
	// mcast.Close as well. The Err check keeps an intentional close from being
	// reported as a failure.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.readLoop(runCtx); err != nil && runCtx.Err() == nil {
			udpErr <- err
		}
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.announceLoop(runCtx)
	}()

	s.log.Info("Discovery started",
		"alias", s.info.Alias,
		"fingerprint", s.info.Fingerprint,
		"protocol", s.info.Protocol,
		"http_port", actualPort,
		"multicast_group", s.cfg.MulticastGroup.String(),
		"multicast_port", s.cfg.MulticastPort,
	)

	select {
	case <-ctx.Done():
		runErr = nil
	case err := <-serveErr:
		runErr = fmt.Errorf("register server: %w", err)
	case err := <-udpErr:
		runErr = fmt.Errorf("multicast listener: %w", err)
	}

	// Teardown order. cancel stops the loops and in-flight register requests.
	// Close unblocks a pending UDP read, the only way to interrupt it. Shutdown
	// stops accepting and lets in-flight handlers finish. Close again if
	// Shutdown exceeds five seconds. Wait for every worker, after which the
	// deferred closeEvents runs.
	cancel()
	_ = mcast.Close()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
		_ = s.httpServer.Close()
	}
	s.wg.Wait()
	return runErr
}

// Announce sends one multicast announcement immediately.
//
// It requires Run to have published the transport and the payloads, and returns
// an error before that. It reads ordinary fields, so callers must not invoke it
// concurrently with Run.
func (s *Service) Announce() error {
	transport := s.mcast.Load()
	if transport == nil || len(s.announcementPayload) == 0 {
		return fmt.Errorf("discovery is not running")
	}
	return transport.Send(s.announcementPayload)
}

// Devices returns a snapshot of the device store, most recently seen first.
func (s *Service) Devices() []Device {
	return s.store.Snapshot()
}

// Events returns device updates. The channel is closed after Run returns.
//
// Events are notifications, not a log: emit drops them when the 64-slot buffer
// is full, so consumers recover authoritative state from Devices.
func (s *Service) Events() <-chan Event {
	return s.events
}

// Port returns the actual register server port after Run has bound it.
func (s *Service) Port() uint16 {
	return uint16(s.port.Load())
}

// Info returns this device's announced information.
//
// Unlike Port, it reads ordinary fields, so calling it from another goroutine
// while Run is initializing races with the port write. The API does not
// currently document that restriction.
func (s *Service) Info() v2.DeviceInfo {
	return s.info
}

// buildPayloads encodes the three outgoing messages once: the announcement, the
// UDP fallback, and the register request body. Senders then only handle bytes,
// and the three stay consistent with each other.
func (s *Service) buildPayloads() error {
	announcement, err := json.Marshal(v2.Announcement{DeviceInfo: s.info, Announce: true})
	if err != nil {
		return fmt.Errorf("marshal announcement: %w", err)
	}
	fallback, err := json.Marshal(v2.Announcement{DeviceInfo: s.info, Announce: false})
	if err != nil {
		return fmt.Errorf("marshal fallback response: %w", err)
	}
	register, err := json.Marshal(s.info)
	if err != nil {
		return fmt.Errorf("marshal register request: %w", err)
	}
	// Written once before any worker starts; the go statements make it visible.
	s.announcementPayload = announcement
	s.fallbackPayload = fallback
	s.registerPayload = register
	return nil
}

func (s *Service) announceLoop(ctx context.Context) {
	// Three sends because UDP drops. The 100ms first delay also gives Serve a
	// window to start: otherwise a peer may register us immediately, get
	// connection refused, and record us as unconfirmed. (Inference; the protocol
	// does not require this.)
	delays := []time.Duration{100 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second}
	for _, delay := range delays {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if err := s.Announce(); err != nil {
			s.log.Warn("Could not send multicast announcement", "error", err)
		}
	}
	if s.cfg.AnnounceInterval <= 0 {
		return
	}

	ticker := time.NewTicker(s.cfg.AnnounceInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Announce(); err != nil {
				s.log.Warn("Could not send multicast announcement", "error", err)
			}
		}
	}
}

func (s *Service) readLoop(ctx context.Context) error {
	transport := s.mcast.Load()
	if transport == nil {
		return fmt.Errorf("multicast transport is not running")
	}
	// One buffer, reused. handleDatagram receives buffer[:n] and runs
	// synchronously; handing it to a goroutine would let the next ReadFrom
	// overwrite the bytes being parsed.
	buffer := make([]byte, maxDatagramSize)
	consecutiveErrors := 0
	for {
		n, source, err := transport.ReadFrom(buffer)
		if err != nil {
			// mcast.Close during teardown is the normal way out: a blocked UDP
			// read does not observe context cancellation.
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			consecutiveErrors++
			s.log.Warn("Could not read multicast datagram", "error", err)
			if consecutiveErrors >= maxConsecutiveReceiveErrors {
				return fmt.Errorf("too many consecutive UDP receive errors: %w", err)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		consecutiveErrors = 0
		s.handleDatagram(ctx, buffer[:n], source)
	}
}

func (s *Service) handleDatagram(ctx context.Context, data []byte, source *net.UDPAddr) {
	// Cheapest checks first: decode in memory, drop our own traffic by
	// fingerprint, and only then do network I/O.
	announcement, err := v2.DecodeAnnouncement(data)
	if err != nil {
		s.log.Debug("Ignoring invalid multicast datagram", "source", source.String(), "error", err)
		return
	}
	// Filter by fingerprint, not by address: multicast loopback returns our own
	// datagrams, and every process on this host shares the same IP.
	if strings.EqualFold(announcement.Fingerprint, s.info.Fingerprint) {
		return
	}
	s.log.Debug("Received discovery message",
		"source", source.String(),
		"alias", announcement.Alias,
		"announce", announcement.Announce,
		"protocol", announcement.Protocol,
		"port", announcement.Port,
	)

	sourceIP, ok := addrFromIP(source.IP)
	if !ok {
		s.log.Debug("Ignoring multicast datagram with invalid source", "source", source.String())
		return
	}
	// Two sources, two levels of trust: the IP comes from the UDP header and is
	// an observed fact on a LAN; the port and protocol come from the JSON and
	// are claims. source.Port is the sender's UDP socket, not its HTTP port.
	address := Address{
		IP:       sourceIP,
		Port:     announcement.Port,
		Protocol: announcement.Protocol,
	}

	if announcement.Announce {
		s.scheduleRegister(ctx, address, announcement.Fingerprint, source)
		return
	}

	// A UDP response is only a fallback: the peer could not or did not answer
	// the register request. Keep it visible, but mark it unconfirmed.
	//
	// Confirmed false means only that the device was heard on multicast: TCP
	// may be blocked, or the peer may not have been listening yet. Discovery
	// working is not evidence that a transfer will.
	s.upsert(Device{
		Alias:       announcement.Alias,
		Version:     announcement.Version,
		DeviceModel: announcement.DeviceModel,
		DeviceType:  announcement.DeviceType,
		Fingerprint: announcement.Fingerprint,
		Download:    announcement.Download,
		Confirmed:   false,
		Addresses:   []Address{address},
		LastSeen:    time.Now(),
	})
}

func (s *Service) scheduleRegister(ctx context.Context, target Address, fingerprint string, source *net.UDPAddr) {
	// Three layers, three failures: the cooldown absorbs repeated announcements
	// from one device, inflight absorbs a second announcement while a request is
	// still open, and the semaphore caps a burst of many devices at once. The key
	// pairs fingerprint with address: a device seen on several interfaces earns
	// one attempt per address, but never two for the same address.
	key := fingerprint + "|" + target.String()
	now := time.Now()
	s.inflightMu.Lock()
	if last, exists := s.lastRegister[key]; exists && now.Sub(last) < registerCooldown {
		s.inflightMu.Unlock()
		return
	}
	if _, exists := s.inflight[key]; exists {
		s.inflightMu.Unlock()
		return
	}
	// Known defect: the cooldown is recorded before the semaphore is acquired,
	// so a request skipped for capacity still waits out the full two seconds.
	s.inflight[key] = struct{}{}
	s.rememberRegisterLocked(key, now)
	s.inflightMu.Unlock()

	select {
	case s.register <- struct{}{}:
	default:
		s.removeInflight(key)
		s.log.Debug("Skipping register request: concurrency limit reached", "target", target.String())
		return
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() { <-s.register }()
		defer s.removeInflight(key)

		registerCtx, cancel := context.WithTimeout(ctx, s.cfg.RegisterTimeout)
		defer cancel()

		device, err := s.registerDevice(registerCtx, target)
		if err != nil {
			if registerCtx.Err() == nil {
				s.log.Debug("Register request failed", "target", target.String(), "error", err)
			}
			// Fall back over UDP to the address the announcement came from, not
			// to announcement.Port: that one is the peer's TCP port. The peer
			// records us as unconfirmed when it receives announce=false.
			if ctx.Err() == nil {
				if transport := s.mcast.Load(); transport != nil {
					if err := transport.SendTo(s.fallbackPayload, source); err != nil {
						s.log.Debug("Could not send UDP fallback response", "target", source.String(), "error", err)
					}
				}
			}
			return
		}
		s.upsert(device)
		s.log.Debug("Registered discovered device", "alias", device.Alias, "target", target.String(), "fingerprint", device.Fingerprint)
	}()
}

func (s *Service) removeInflight(key string) {
	s.inflightMu.Lock()
	delete(s.inflight, key)
	s.inflightMu.Unlock()
}

// The cooldown table is bounded: past 4096 entries, drop anything older than ten
// minutes; if that is not enough, start over. Losing cooldown state costs a few
// extra register requests, which is acceptable.
func (s *Service) rememberRegisterLocked(key string, now time.Time) {
	if len(s.lastRegister) > maxRegisterCooldownEntries {
		cutoff := now.Add(-registerCooldownRetention)
		for candidate, attempted := range s.lastRegister {
			if attempted.Before(cutoff) {
				delete(s.lastRegister, candidate)
			}
		}
		if len(s.lastRegister) > maxRegisterCooldownEntries {
			s.lastRegister = make(map[string]time.Time)
		}
	}
	s.lastRegister[key] = now
}

// upsert is the single funnel: a successful outgoing register, an incoming
// register request, and a UDP fallback all enter the store here, and the store
// decides whether an event is emitted.
func (s *Service) upsert(device Device) {
	// isNew and changed select the event kind. A LastSeen refresh alone is not a
	// change, otherwise every heartbeat would emit an update.
	stored, isNew, changed, err := s.store.Upsert(device)
	if err != nil {
		s.log.Warn("Ignoring device update", "fingerprint", device.Fingerprint, "error", err)
		return
	}
	if !isNew && !changed {
		return
	}
	s.emit(Event{Device: stored, New: isNew})
}

func (s *Service) emit(event Event) {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	// Workers may still emit during shutdown: drop instead of sending on a
	// closed channel.
	if s.eventsClosed {
		return
	}
	// Non-blocking send: a full buffer drops the event so the network path is
	// never held up by a slow consumer. Consumers recover from Devices instead.
	select {
	case s.events <- event:
	default:
		s.log.Debug("Dropping device event: event buffer full", "fingerprint", event.Device.Fingerprint)
	}
}

// closeEvents is idempotent; a second call does not panic.
func (s *Service) closeEvents() {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	if s.eventsClosed {
		return
	}
	s.eventsClosed = true
	close(s.events)
}

func (s *Service) registerDevice(ctx context.Context, target Address) (Device, error) {
	if len(s.registerPayload) == 0 {
		return Device{}, fmt.Errorf("register payload is not initialized")
	}

	url := string(target.Protocol) + "://" + net.JoinHostPort(target.IP.String(), strconv.Itoa(int(target.Port))) + v2.RegisterPath
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(s.registerPayload))
	if err != nil {
		return Device{}, fmt.Errorf("create register request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := s.httpClient.Do(request)
	if err != nil {
		return Device{}, fmt.Errorf("send register request: %w", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxRegisterBodySize+1))
	if err != nil {
		return Device{}, fmt.Errorf("read register response: %w", err)
	}
	if len(body) > maxRegisterBodySize {
		return Device{}, fmt.Errorf("register response exceeds %d bytes", maxRegisterBodySize)
	}
	if response.StatusCode != http.StatusOK {
		return Device{}, fmt.Errorf("register returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}

	info, err := v2.DecodeRegisterResponse(body)
	if err != nil {
		return Device{}, err
	}

	fingerprint := info.Fingerprint
	if target.Protocol == v2.ProtocolHTTPS {
		if response.TLS == nil || len(response.TLS.PeerCertificates) == 0 {
			return Device{}, fmt.Errorf("HTTPS register response carried no peer certificate")
		}
		fingerprint = fingerprintDER(response.TLS.PeerCertificates[0].Raw)
	} else if fingerprint == "" {
		return Device{}, fmt.Errorf("register response did not include a fingerprint")
	}

	return Device{
		Alias:       info.Alias,
		Version:     info.Version,
		DeviceModel: info.DeviceModel,
		DeviceType:  info.DeviceType,
		Fingerprint: fingerprint,
		Download:    info.Download,
		Confirmed:   true,
		Addresses:   []Address{target},
		LastSeen:    time.Now(),
	}, nil
}

// Method patterns let ServeMux dispatch on the method, so handlers do not
// inspect r.Method. Unregistered methods yield 405, unknown paths 404, and a
// GET pattern also matches HEAD.
func (s *Service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+v2.RegisterPath, s.handleRegister)
	mux.HandleFunc("GET "+v2.InfoPath, s.handleInfo)
	return mux
}

// handleRegister narrows trust one step at a time: body size, syntax and
// fields, client certificate, source address, fingerprint decision, self
// filter, store, reply.
//
// The fingerprint decision is the only place where an observed fact overrides a
// claim: over TLS the certificate wins, over plain HTTP the JSON is all there is.
func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	// The cap applies while reading, not after: Read itself fails. Exceeding it
	// is 413; other read errors are 400.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRegisterBodySize))
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read request body", http.StatusBadRequest)
		}
		return
	}
	info, err := v2.DecodeRegister(body)
	if err != nil {
		http.Error(w, "invalid register request", http.StatusBadRequest)
		return
	}

	// A completed TLS handshake does not make the peer trusted: ClientAuth is
	// RequireAnyClientCert, so any self-signed certificate is accepted. Check
	// validity and the self-signature here; compare fingerprints below.
	var certFingerprint string
	if r.TLS != nil {
		if len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusUnauthorized)
			return
		}
		if err := verifySelfSignedCertificate(r.TLS.PeerCertificates[0]); err != nil {
			http.Error(w, "invalid client certificate", http.StatusUnauthorized)
			return
		}
		certFingerprint = fingerprintDER(r.TLS.PeerCertificates[0].Raw)
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		http.Error(w, "invalid remote address", http.StatusBadRequest)
		return
	}
	remoteIP, err := netip.ParseAddr(host)
	if err != nil {
		http.Error(w, "invalid remote address", http.StatusBadRequest)
		return
	}
	// Fold ::ffff:192.168.1.1 into 192.168.1.1; otherwise one device yields two
	// distinct Address keys and escapes deduplication.
	remoteIP = remoteIP.Unmap()

	fingerprint := info.Fingerprint
	if certFingerprint != "" {
		// The claim contradicts the certificate: do not store it, but still
		// answer 200. That hides the local policy and stops peers from retrying,
		// at the cost of one-sided trust: the peer records us as confirmed while
		// we record nothing.
		if !strings.EqualFold(info.Fingerprint, certFingerprint) {
			s.log.Warn("Ignoring register request: fingerprint does not match client certificate",
				"remote", remoteIP.String(), "claimed", info.Fingerprint, "certificate", certFingerprint)
			writeJSON(w, s.registerResponse())
			return
		}
		fingerprint = certFingerprint
	}
	// Self filter: multicast loopback and several processes on one host can
	// deliver a registration for our own fingerprint.
	if strings.EqualFold(fingerprint, s.info.Fingerprint) {
		writeJSON(w, s.registerResponse())
		return
	}

	// Trusted registration: identity from the certificate (TLS) or from the
	// claim (plain HTTP); the IP from the TCP peer, port and protocol from JSON.
	s.upsert(Device{
		Alias:       info.Alias,
		Version:     info.Version,
		DeviceModel: info.DeviceModel,
		DeviceType:  info.DeviceType,
		Fingerprint: fingerprint,
		Download:    info.Download,
		Confirmed:   true,
		Addresses: []Address{{
			IP:       remoteIP,
			Port:     info.Port,
			Protocol: info.Protocol,
		}},
		LastSeen: time.Now(),
	})

	writeJSON(w, s.registerResponse())
}

// handleInfo is a read-only debugging endpoint and plays no part in discovery.
// Over HTTPS it also requires a client certificate, because ClientAuth is a
// connection-level setting with no per-path exemption.
func (s *Service) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.registerResponse())
}

// registerResponse deliberately omits port and protocol: the caller has just
// reached this device and already knows both.
func (s *Service) registerResponse() v2.RegisterResponse {
	return v2.RegisterResponse{
		Alias:       s.info.Alias,
		Version:     s.info.Version,
		DeviceModel: s.info.DeviceModel,
		DeviceType:  s.info.DeviceType,
		Fingerprint: s.info.Fingerprint,
		Download:    s.info.Download,
	}
}

// writeJSON writes the status before the body: once encoding starts the status
// can no longer change. Every value encoded here is a plain struct.
func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(value)
}

// wrapServeListener bounds simultaneous accepted TCP connections and, for
// HTTPS, wraps the limited listener in TLS. The limiter must stay inside TLS:
// http.Server recognizes TLS by the concrete *tls.Conn type, and an outer
// wrapper would hide it, leaving r.TLS nil in handlers.
//
// limit must be positive. tlsConfig must be non-nil when protocol is HTTPS.
func wrapServeListener(listener net.Listener, protocol v2.Protocol, tlsConfig *tls.Config, limit int) net.Listener {
	listener = netutil.LimitListener(listener, limit)
	if protocol == v2.ProtocolHTTPS {
		listener = tls.NewListener(listener, tlsConfig)
	}
	return listener
}

// serverTLSConfig requires a client certificate without trusting a CA.
// RequireAndVerifyClientCert would need a pool of trusted CAs in ClientCAs, and
// LocalSend peers are self-signed; trust is established by comparing
// fingerprints in the handler instead. Because ClientAuth is connection-level,
// even GET /info requires a certificate over HTTPS.
func (s *Service) serverTLSConfig() *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{s.cfg.Identity.Certificate()},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS12,
		// RequireAnyClientCert intentionally skips CA verification, matching
		// LocalSend's self-signed identity model. The handler checks the
		// certificate's signature and validity before trusting its fingerprint.
	}
}

func newRegisterClient(identity *Identity) *http.Client {
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{identity.Certificate()},
		MinVersion:   tls.VersionTLS12,
		// Discovery has no pinned peer fingerprint yet: LocalSend peers use
		// self-signed certificates. This accepts any currently valid
		// certificate for the register exchange only and records its SHA-256
		// fingerprint; file-transfer connections must pin that fingerprint.
		// There is no global TLS verification switch in this program.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("peer did not present a certificate")
			}
			return verifySelfSignedCertificate(state.PeerCertificates[0])
		},
	}

	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func addrFromIP(ip net.IP) (netip.Addr, bool) {
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, false
	}
	return address.Unmap(), true
}

// verifySelfSignedCertificate checks only that the certificate is currently
// valid and signed by itself. This is trust on first use: the identity is the
// SHA-256 fingerprint, not a CA.
func verifySelfSignedCertificate(certificate *x509.Certificate) error {
	now := time.Now()
	if now.Before(certificate.NotBefore) || now.After(certificate.NotAfter) {
		return fmt.Errorf("certificate is not valid at %s", now.Format(time.RFC3339))
	}
	if err := certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature); err != nil {
		return fmt.Errorf("certificate is not self-signed: %w", err)
	}
	return nil
}
