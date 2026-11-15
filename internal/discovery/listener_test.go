package discovery

import (
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns: make(chan net.Conn, 2),
		done:  make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

func TestServeListenerLimitsConnections(t *testing.T) {
	tests := []struct {
		name      string
		protocol  v2.Protocol
		tlsConfig *tls.Config
	}{
		{name: "http", protocol: v2.ProtocolHTTP},
		{name: "https", protocol: v2.ProtocolHTTPS, tlsConfig: testTLSConfig(t)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inner := newPipeListener()
			listener := wrapServeListener(inner, test.protocol, test.tlsConfig, 1)
			t.Cleanup(func() { _ = listener.Close() })

			serverConn1, clientConn1 := net.Pipe()
			t.Cleanup(func() { _ = clientConn1.Close() })
			inner.conns <- serverConn1

			first, err := listener.Accept()
			if err != nil {
				t.Fatalf("first Accept: %v", err)
			}
			t.Cleanup(func() { _ = first.Close() })
			if test.protocol == v2.ProtocolHTTPS {
				if _, ok := first.(*tls.Conn); !ok {
					t.Fatalf("first Accept returned %T, want *tls.Conn", first)
				}
			}

			serverConn2, clientConn2 := net.Pipe()
			t.Cleanup(func() { _ = clientConn2.Close() })
			inner.conns <- serverConn2

			accepted := make(chan net.Conn, 1)
			acceptErr := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					acceptErr <- err
					return
				}
				accepted <- conn
			}()

			select {
			case conn := <-accepted:
				_ = conn.Close()
				t.Fatal("second Accept returned while the only slot was in use")
			case err := <-acceptErr:
				t.Fatalf("second Accept failed: %v", err)
			case <-time.After(200 * time.Millisecond):
			}

			if err := first.Close(); err != nil {
				t.Fatalf("close first connection: %v", err)
			}

			select {
			case conn := <-accepted:
				_ = conn.Close()
			case err := <-acceptErr:
				t.Fatalf("second Accept after release: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("second Accept did not return after the first connection was closed")
			}
		})
	}
}

func TestServeListenerHTTPSPreservesTLSState(t *testing.T) {
	serverConfig := testTLSConfig(t)
	clientIdentity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	rawListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := wrapServeListener(rawListener, v2.ProtocolHTTPS, serverConfig, 4)
	t.Cleanup(func() { _ = listener.Close() })

	type observation struct {
		tls             bool
		certFingerprint string
	}
	observed := make(chan observation, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := observation{tls: r.TLS != nil}
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			result.certFingerprint = fingerprintDER(r.TLS.PeerCertificates[0].Raw)
		}
		observed <- result
		w.WriteHeader(http.StatusNoContent)
	})}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case <-serveErr:
		case <-time.After(time.Second):
		}
	})

	transport := &http.Transport{TLSClientConfig: &tls.Config{
		Certificates:       []tls.Certificate{clientIdentity.Certificate()},
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}}
	client := &http.Client{Transport: transport}
	defer transport.CloseIdleConnections()

	response, err := client.Get("https://" + listener.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
	}

	select {
	case result := <-observed:
		if !result.tls {
			t.Fatal("handler saw r.TLS == nil")
		}
		if result.certFingerprint != clientIdentity.Fingerprint() {
			t.Errorf("client certificate fingerprint = %s, want %s", result.certFingerprint, clientIdentity.Fingerprint())
		}
	case <-time.After(time.Second):
		t.Fatal("handler was not called")
	}
}

func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{identity.Certificate()},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
}
