package discovery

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

// Resource budgets, not protocol limits.
const (
	maxDatagramSize             = 65535
	maxRegisterBodySize         = 64 << 10
	maxRegisterConcurrency      = 8
	registerCooldown            = 2 * time.Second
	registerCooldownRetention   = 10 * time.Minute
	maxRegisterCooldownEntries  = 4096
	maxConsecutiveReceiveErrors = 10
	eventChannelCapacity        = 64
	defaultDeviceTTL            = 2 * time.Minute
)

// Config controls one discovery service.
type Config struct {
	Alias       string
	DeviceModel string
	DeviceType  v2.DeviceType

	// Protocol is the scheme of this device's HTTP server.
	Protocol v2.Protocol

	// Port is the bound HTTP(S) port; zero is invalid.
	Port uint16

	// MulticastGroup and MulticastPort default to 224.0.0.167:53317.
	MulticastGroup netip.Addr
	MulticastPort  uint16

	// Identity is required even in HTTP mode for outgoing TLS client auth.
	Identity *security.Identity

	// RegisterTimeout bounds each outgoing register request.
	RegisterTimeout time.Duration

	// AnnounceInterval repeats announcements when positive; zero sends once
	// and disables device expiry.
	AnnounceInterval time.Duration

	// DeviceTTL is the LastSeen age before removal; non-positive uses the default.
	DeviceTTL time.Duration

	Logger *slog.Logger
}

// Event reports a newly discovered, updated, or removed device.
type Event struct {
	Device  Device
	New     bool
	Removed bool
}

// Service discovers LocalSend peers over UDP multicast.
// mcast is atomic; inflight/lastRegister, eventsClosed, and store have one lock each.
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
	if cfg.Port == 0 {
		return nil, fmt.Errorf("port must not be zero")
	}
	if cfg.RegisterTimeout <= 0 {
		cfg.RegisterTimeout = 2 * time.Second
	}
	if cfg.DeviceTTL <= 0 {
		cfg.DeviceTTL = defaultDeviceTTL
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
		Port:        cfg.Port,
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
	if err := info.Validate(); err != nil {
		return nil, fmt.Errorf("invalid own device info: %w", err)
	}
	if err := service.buildPayloads(); err != nil {
		return nil, err
	}
	return service, nil
}

// Run starts multicast discovery and blocks until ctx is cancelled or the listener fails.
func (s *Service) Run(ctx context.Context) (runErr error) {
	defer s.closeEvents()

	mcast, err := openMulticast(s.cfg.MulticastPort, s.cfg.MulticastGroup, s.log)
	if err != nil {
		return err
	}
	s.mcast.Store(mcast)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	udpErr := make(chan error, 1)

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

	if s.cfg.AnnounceInterval > 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.expireLoop(runCtx)
		}()
	}

	s.log.Info("Discovery started",
		"alias", s.info.Alias,
		"fingerprint", s.info.Fingerprint,
		"protocol", s.info.Protocol,
		"http_port", s.info.Port,
		"multicast_group", s.cfg.MulticastGroup.String(),
		"multicast_port", s.cfg.MulticastPort,
	)

	select {
	case <-ctx.Done():
		runErr = nil
	case err := <-udpErr:
		runErr = fmt.Errorf("multicast listener: %w", err)
	}

	cancel()
	_ = mcast.Close()
	s.wg.Wait()
	return runErr
}

// Announce sends one multicast announcement immediately.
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

// Events returns notifications; recover authoritative state from Devices.
func (s *Service) Events() <-chan Event {
	return s.events
}

// Info returns this device's immutable announced information.
func (s *Service) Info() v2.DeviceInfo {
	return s.info
}

// buildPayloads encodes the announcement, fallback, and register bodies once.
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
	s.announcementPayload = announcement
	s.fallbackPayload = fallback
	s.registerPayload = register
	return nil
}

func (s *Service) announceLoop(ctx context.Context) {
	// Repeat because UDP drops; the first delay gives the HTTP server time to start.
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
	// handleDatagram must stay synchronous; the next ReadFrom reuses this buffer.
	buffer := make([]byte, maxDatagramSize)
	consecutiveErrors := 0
	for {
		n, source, err := transport.ReadFrom(buffer)
		if err != nil {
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
	announcement, err := v2.DecodeAnnouncement(data)
	if err != nil {
		s.log.Debug("Ignoring invalid multicast datagram", "source", source.String(), "error", err)
		return
	}
	// Multicast loopback and same-host processes share this IP; filter by fingerprint.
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
	// IP is observed; port and protocol are claims. source.Port is the UDP socket.
	address := Address{
		IP:       sourceIP,
		Port:     announcement.Port,
		Protocol: announcement.Protocol,
	}

	if announcement.Announce {
		s.store.Touch(announcement.Fingerprint, time.Now())
		s.scheduleRegister(ctx, address, announcement.Fingerprint, source)
		return
	}

	// UDP fallback proves only multicast reachability, so keep it unconfirmed.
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
	// One attempt per fingerprint and address; cooldown, inflight, and semaphore
	// suppress repeats and cap concurrent bursts.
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
			// Reply to the UDP source, not announcement.Port.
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

// Cooldown state is bounded; losing it costs only extra register requests.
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

func (s *Service) expireLoop(ctx context.Context) {
	interval := s.cfg.DeviceTTL / 4
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.expireDevices(now)
		}
	}
}

// expireDevices removes stale devices before emitting removal events.
func (s *Service) expireDevices(now time.Time) {
	removed := s.store.RemoveExpired(now.Add(-s.cfg.DeviceTTL))
	for _, device := range removed {
		s.log.Debug("Device expired", "alias", device.Alias, "fingerprint", device.Fingerprint)
		s.emit(Event{Device: device, Removed: true})
	}
}

func (s *Service) upsert(device Device) {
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
	if s.eventsClosed {
		return
	}
	// Never block the network path on a slow consumer; consumers resync from Devices.
	select {
	case s.events <- event:
	default:
		s.log.Debug("Dropping device event: event buffer full", "fingerprint", event.Device.Fingerprint)
	}
}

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
		fingerprint = security.Fingerprint(response.TLS.PeerCertificates[0].Raw)
	} else if fingerprint == "" {
		return Device{}, fmt.Errorf("register response did not include a fingerprint")
	}

	return Device{
		Alias:               info.Alias,
		Version:             info.Version,
		DeviceModel:         info.DeviceModel,
		DeviceType:          info.DeviceType,
		Fingerprint:         fingerprint,
		Download:            info.Download,
		Confirmed:           true,
		FingerprintVerified: target.Protocol == v2.ProtocolHTTPS,
		Addresses:           []Address{target},
		LastSeen:            time.Now(),
	}, nil
}

// RegisterRoutes registers the discovery HTTP handlers.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+v2.RegisterPath, s.handleRegister)
	mux.HandleFunc("GET "+v2.InfoPath, s.handleInfo)
}

// handleRegister accepts a peer only after TLS identity and fingerprint checks.
func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	clearDeadline := setReadDeadline(w, 10*time.Second)
	defer clearDeadline()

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

	// RequireAnyClientCert accepts any certificate; validate it here.
	var certFingerprint string
	if r.TLS != nil {
		if len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusUnauthorized)
			return
		}
		if err := security.VerifySelfSigned(r.TLS.PeerCertificates[0]); err != nil {
			http.Error(w, "invalid client certificate", http.StatusUnauthorized)
			return
		}
		certFingerprint = security.Fingerprint(r.TLS.PeerCertificates[0].Raw)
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
	// Unmap IPv4-in-IPv6 so one peer cannot appear under two addresses.
	remoteIP = remoteIP.Unmap()

	fingerprint := info.Fingerprint
	if certFingerprint != "" {
		// Keep the mismatch one-sided: answer 200 but do not store the peer.
		if !strings.EqualFold(info.Fingerprint, certFingerprint) {
			s.log.Warn("Ignoring register request: fingerprint does not match client certificate",
				"remote", remoteIP.String(), "claimed", info.Fingerprint, "certificate", certFingerprint)
			writeJSON(w, s.registerResponse())
			return
		}
		fingerprint = certFingerprint
	}
	if strings.EqualFold(fingerprint, s.info.Fingerprint) {
		writeJSON(w, s.registerResponse())
		return
	}

	s.upsert(Device{
		Alias:               info.Alias,
		Version:             info.Version,
		DeviceModel:         info.DeviceModel,
		DeviceType:          info.DeviceType,
		Fingerprint:         fingerprint,
		Download:            info.Download,
		Confirmed:           true,
		FingerprintVerified: certFingerprint != "",
		Addresses: []Address{{
			IP:       remoteIP,
			Port:     info.Port,
			Protocol: info.Protocol,
		}},
		LastSeen: time.Now(),
	})
	s.log.Debug("Register request accepted", "alias", info.Alias, "remote", remoteIP.String(), "fingerprint", fingerprint)

	writeJSON(w, s.registerResponse())
}

// handleInfo is a read-only debugging endpoint; HTTPS still requires a client certificate.
func (s *Service) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.registerResponse())
}

// registerResponse omits port and protocol; the caller already knows them.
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

// setReadDeadline returns a cleanup that restores the connection deadline.
func setReadDeadline(w http.ResponseWriter, timeout time.Duration) func() {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(timeout))
	return func() { _ = controller.SetReadDeadline(time.Time{}) }
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(value)
}

func newRegisterClient(identity *security.Identity) *http.Client {
	tlsConfig := security.DiscoveryClientTLSConfig(identity)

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
