package security

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"strings"
	"time"
)

// ServerTLSConfig requires a client certificate but does not build a CA chain.
// Callers must still verify the certificate and fingerprint.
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

// DiscoveryClientTLSConfig accepts a valid self-signed peer for discovery only.
// Transfer connections must pin the recorded fingerprint.
func DiscoveryClientTLSConfig(identity *Identity) *tls.Config {
	return &tls.Config{
		Certificates:         []tls.Certificate{identity.Certificate()},
		GetClientCertificate: clientCertificate(identity),
		MinVersion:           tls.VersionTLS12,
		// Scoped TOFU for discovery; verification runs in VerifyConnection.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return fmt.Errorf("peer did not present a certificate")
			}
			return VerifySelfSigned(state.PeerCertificates[0])
		},
	}
}

// PinnedClientTLSConfig rejects any peer certificate whose SHA-256 differs.
func PinnedClientTLSConfig(identity *Identity, fingerprint string) *tls.Config {
	expected := strings.ToUpper(strings.TrimSpace(fingerprint))
	return &tls.Config{
		Certificates:         []tls.Certificate{identity.Certificate()},
		GetClientCertificate: clientCertificate(identity),
		MinVersion:           tls.VersionTLS12,
		// The fingerprint check below replaces CA verification.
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
