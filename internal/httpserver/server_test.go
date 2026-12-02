package httpserver

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"localsend-go/internal/security"
)

func TestServeHTTP(t *testing.T) {
	server, err := New(Config{Port: 0, Limit: 4, Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if server.Port() == 0 {
		t.Fatal("Port() returned 0 after binding")
	}
	if server.Addr() == nil {
		t.Fatal("Addr() returned nil")
	}

	sawTLS := make(chan bool, 1)
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawTLS <- r.TLS != nil
			w.WriteHeader(http.StatusNoContent)
		}))
	}()

	response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", server.Port()))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.StatusCode)
	}
	select {
	case tls := <-sawTLS:
		if tls {
			t.Error("handler saw TLS on a plain HTTP server")
		}
	case <-time.After(time.Second):
		t.Fatal("handler was not called")
	}

	cancel()
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}

func TestServeTLS(t *testing.T) {
	serverIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	clientIdentity, err := security.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(Config{
		Port:      0,
		Limit:     4,
		TLSConfig: security.ServerTLSConfig(serverIdentity),
		Logger:    testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}

	type observation struct {
		tls             bool
		certFingerprint string
	}
	observed := make(chan observation, 1)
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			result := observation{tls: r.TLS != nil}
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				result.certFingerprint = security.Fingerprint(r.TLS.PeerCertificates[0].Raw)
			}
			observed <- result
			w.WriteHeader(http.StatusNoContent)
		}))
	}()

	transport := &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{clientIdentity.Certificate()},
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}}
	client := &http.Client{Transport: transport}
	defer transport.CloseIdleConnections()

	response, err := client.Get(fmt.Sprintf("https://127.0.0.1:%d/", server.Port()))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.StatusCode)
	}
	select {
	case result := <-observed:
		if !result.tls {
			t.Error("handler saw r.TLS == nil")
		}
		if result.certFingerprint != clientIdentity.Fingerprint() {
			t.Errorf("client fingerprint = %s, want %s", result.certFingerprint, clientIdentity.Fingerprint())
		}
	case <-time.After(time.Second):
		t.Fatal("handler was not called")
	}

	cancel()
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
}

func TestServeLimitsConnections(t *testing.T) {
	server, err := New(Config{Port: 0, Limit: 1, Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{}, 2)
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			served <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		}))
	}()
	t.Cleanup(func() {
		cancel()
		<-serveErr
		_ = server.Close()
	})

	first, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", server.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	second, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", server.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Write([]byte("GET / HTTP/1.1\r\nHost: localhost\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
		t.Fatal("second connection was served while the only slot was in use")
	case <-time.After(200 * time.Millisecond):
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("second connection was not served after the first closed")
	}
}

func TestNewRejectsInvalidLimit(t *testing.T) {
	if _, err := New(Config{Port: 0, Limit: 0}); err == nil {
		t.Fatal("New accepted a non-positive connection limit")
	}
}

func TestServeRejectsNilHandler(t *testing.T) {
	server, err := New(Config{Port: 0, Limit: 1, Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	if err := server.Serve(context.Background(), nil); err == nil {
		t.Fatal("Serve accepted a nil handler")
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1}))
}
