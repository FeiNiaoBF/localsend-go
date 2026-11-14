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
)

const (
	maxDatagramSize             = 65535
	maxRegisterBodySize         = 64 << 10
	maxRegisterConcurrency      = 8
	registerCooldown            = 2 * time.Second
	registerCooldownRetention   = 10 * time.Minute
	maxRegisterCooldownEntries  = 4096
	maxConsecutiveReceiveErrors = 10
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
func (s *Service) Run(ctx context.Context) (runErr error) {
	defer s.closeEvents()

	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", s.cfg.HTTPPort))
	if err != nil {
		return fmt.Errorf("listen on TCP port %d: %w", s.cfg.HTTPPort, err)
	}
	actualPort := uint16(listener.Addr().(*net.TCPAddr).Port)
	s.port.Store(uint32(actualPort))
	s.info.Port = actualPort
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
	s.mcast.Store(mcast)

	s.httpServer = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	serveErr := make(chan error, 1)
	udpErr := make(chan error, 1)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		serveListener := listener
		if s.cfg.Protocol == v2.ProtocolHTTPS {
			serveListener = tls.NewListener(listener, s.serverTLSConfig())
		}
		err := s.httpServer.Serve(serveListener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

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
func (s *Service) Events() <-chan Event {
	return s.events
}

// Port returns the actual register server port after Run has bound it.
func (s *Service) Port() uint16 {
	return uint16(s.port.Load())
}

// Info returns this device's announced information.
func (s *Service) Info() v2.DeviceInfo {
	return s.info
}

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

func (s *Service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+v2.RegisterPath, s.handleRegister)
	mux.HandleFunc("GET "+v2.InfoPath, s.handleInfo)
	return mux
}

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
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

	actualProtocol := v2.ProtocolHTTP
	var certFingerprint string
	if r.TLS != nil {
		actualProtocol = v2.ProtocolHTTPS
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
	if info.Protocol != actualProtocol {
		http.Error(w, "protocol does not match the transport", http.StatusBadRequest)
		return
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
	remoteIP = remoteIP.Unmap()

	fingerprint := info.Fingerprint
	if certFingerprint != "" {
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
			Protocol: actualProtocol,
		}},
		LastSeen: time.Now(),
	})

	writeJSON(w, s.registerResponse())
}

func (s *Service) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.registerResponse())
}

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

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(value)
}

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
