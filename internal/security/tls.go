package security

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"strings"
	"time"
)

// ServerTLSConfig returns the TLS policy for the LocalSend HTTP(S) server.
//
// It requires a client certificate but does not build a CA chain: LocalSend
// peers use self-signed certificates. This function only enforces certificate
// presence; callers must verify the presented certificate with VerifySelfSigned
// and compare its fingerprint before trusting the peer.
func ServerTLSConfig(identity *Identity) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{identity.Certificate()},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
}

func clientCertificate(identity *Identity) func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	return func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		certificate := identity.Certificate()
		return &certificate, nil
	}
}

// DiscoveryClientTLSConfig returns the TLS policy for register requests sent
// during discovery.
//
// Discovery has no pinned peer fingerprint yet, so this policy accepts any
// currently valid, self-signed peer certificate and records its fingerprint.
// File-transfer connections must pin that fingerprint; this configuration is
// intentionally scoped to the discovery HTTP transport.
func DiscoveryClientTLSConfig(identity *Identity) *tls.Config {
	return &tls.Config{
		Certificates:         []tls.Certificate{identity.Certificate()},
		GetClientCertificate: clientCertificate(identity),
		MinVersion:           tls.VersionTLS12,
		// Scoped trust-on-first-use for discovery only. There is no global
		// certificate-verification switch in this program.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("peer did not present a certificate")
			}
			return VerifySelfSigned(state.PeerCertificates[0])
		},
	}
}

// PinnedClientTLSConfig returns the client policy for a transfer with a known
// peer certificate fingerprint. It presents identity as the client certificate
// and rejects any peer certificate whose SHA-256 differs; it never falls back to
// trust-on-first-use.
func PinnedClientTLSConfig(identity *Identity, fingerprint string) *tls.Config {
	expected := strings.ToUpper(strings.TrimSpace(fingerprint))
	return &tls.Config{
		Certificates:         []tls.Certificate{identity.Certificate()},
		GetClientCertificate: clientCertificate(identity),
		MinVersion:           tls.VersionTLS12,
		// CA verification is replaced by the explicit fingerprint check below.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("peer did not present a certificate")
			}
			certificate := state.PeerCertificates[0]
			if err := VerifySelfSigned(certificate); err != nil {
				return err
			}
			actual := Fingerprint(certificate.Raw)
			if actual != expected {
				return fmt.Errorf("peer certificate fingerprint mismatch: expected %s, got %s", expected, actual)
			}
			return nil
		},
	}
}

// VerifySelfSigned checks that certificate is currently valid and signed by
// its own key. The peer identity is its SHA-256 fingerprint, not a CA chain.
func VerifySelfSigned(certificate *x509.Certificate) error {
	now := time.Now()
	if now.Before(certificate.NotBefore) || now.After(certificate.NotAfter) {
		return fmt.Errorf("certificate is not valid at %s", now.Format(time.RFC3339))
	}
	if err := certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature); err != nil {
		return fmt.Errorf("certificate is not self-signed: %w", err)
	}
	return nil
}
