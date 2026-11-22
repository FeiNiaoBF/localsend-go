// Package httpserver owns the LocalSend TCP listener, TLS wrapping, and limits.
package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/net/netutil"
)

const shutdownTimeout = 5 * time.Second

// Config controls the HTTP(S) server. TLSConfig is nil for plain HTTP.
type Config struct {
	Port      uint16
	TLSConfig *tls.Config
	Limit     int

	ReadHeaderTimeout time.Duration
	// Leave whole-request timeouts zero when handlers manage long transfers.
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	IdleTimeout    time.Duration
	MaxHeaderBytes int

	Logger *slog.Logger
}

// Server is a bound HTTP(S) server.
type Server struct {
	listener net.Listener
	port     uint16
	cfg      Config
	log      *slog.Logger

	serveMu sync.Mutex
	served  bool

	closeOnce sync.Once
}

// New binds the port and applies the connection limit and optional TLS wrapper.
func New(cfg Config) (*Server, error) {
	if cfg.Limit <= 0 {
		return nil, fmt.Errorf("connection limit must be positive")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	rawListener, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		return nil, fmt.Errorf("listen on TCP port %d: %w", cfg.Port, err)
	}
	actualPort := uint16(rawListener.Addr().(*net.TCPAddr).Port)
	listener := wrapListener(rawListener, cfg.TLSConfig, cfg.Limit)

	return &Server{
		listener: listener,
		port:     actualPort,
		cfg:      cfg,
		log:      cfg.Logger,
	}, nil
}

// Port returns the bound TCP port.
func (s *Server) Port() uint16 {
	return s.port
}

// Addr returns the bound address.
func (s *Server) Addr() net.Addr {
	return s.listener.Addr()
}

// Serve runs until ctx is cancelled or the listener fails.
func (s *Server) Serve(ctx context.Context, handler http.Handler) error {
	if handler == nil {
		return fmt.Errorf("handler must not be nil")
	}

	s.serveMu.Lock()
	if s.served {
		s.serveMu.Unlock()
		return fmt.Errorf("server is already serving")
	}
	s.served = true
	s.serveMu.Unlock()

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		ReadTimeout:       s.cfg.ReadTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
		MaxHeaderBytes:    s.cfg.MaxHeaderBytes,
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(s.listener)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		err := server.Shutdown(shutdownCtx)
		cancel()
		if err != nil {
			s.log.Warn("HTTP shutdown timed out", "error", err)
			_ = server.Close()
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case err := <-serveErr:
		if err == nil {
			return fmt.Errorf("HTTP server stopped unexpectedly")
		}
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	}
}

// Close releases the listener; it is safe to call more than once.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.listener.Close()
	})
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// wrapListener limits connections below TLS so http.Server still sees *tls.Conn.
func wrapListener(listener net.Listener, tlsConfig *tls.Config, limit int) net.Listener {
	listener = netutil.LimitListener(listener, limit)
	if tlsConfig != nil {
		listener = tls.NewListener(listener, tlsConfig)
	}
	return listener
}
