// Package security owns the LocalSend device identity and discovery TLS trust
// policies.
package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	certFileName = "cert.pem"
	keyFileName  = "key.pem"
)

// Identity is the self-signed TLS identity used for LocalSend discovery.
// In HTTPS mode its SHA-256 fingerprint identifies this device and its
// certificate is presented as a client certificate to other peers.
type Identity struct {
	certificate tls.Certificate
	fingerprint string
}

// GenerateIdentity creates an ephemeral self-signed identity. Use
// LoadOrCreateIdentity to keep the fingerprint stable across restarts.
func GenerateIdentity() (*Identity, error) {
	identity, _, _, err := generateIdentityPEM()
	return identity, err
}

// LoadOrCreateIdentity loads cert.pem and key.pem from dir. Missing files are
// generated and written atomically; a partially present or unreadable pair is
// an error rather than a silent replacement.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	if dir == "" {
		return nil, fmt.Errorf("identity directory must not be empty")
	}

	certPath := filepath.Join(dir, certFileName)
	keyPath := filepath.Join(dir, keyFileName)
	certExists, err := fileExists(certPath)
	if err != nil {
		return nil, err
	}
	keyExists, err := fileExists(keyPath)
	if err != nil {
		return nil, err
	}

	switch {
	case certExists && keyExists:
		return loadIdentity(certPath, keyPath)
	case certExists || keyExists:
		return nil, fmt.Errorf("incomplete identity in %s: both %s and %s are required", dir, certFileName, keyFileName)
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create identity directory: %w", err)
	}
	identity, certPEM, keyPEM, err := generateIdentityPEM()
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return nil, fmt.Errorf("write certificate: %w", err)
	}
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		// Do not leave a half-written identity that the next start rejects.
		_ = os.Remove(certPath)
		return nil, fmt.Errorf("write private key: %w", err)
	}
	return identity, nil
}

// Fingerprint returns the uppercase hex SHA-256 of the certificate in DER
// form, matching the LocalSend HTTPS fingerprint format.
func (i *Identity) Fingerprint() string {
	return i.fingerprint
}

// Certificate returns the TLS certificate and private key.
func (i *Identity) Certificate() tls.Certificate {
	return i.certificate
}

func loadIdentity(certPath, keyPath string) (*Identity, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read private key: %w", err)
	}
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load certificate pair: %w", err)
	}
	if len(certificate.Certificate) == 0 {
		return nil, fmt.Errorf("certificate file contains no certificate")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("parse certificate: %w", err)
	}
	certificate.Leaf = leaf
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, fmt.Errorf("certificate is not valid at %s (valid %s to %s); remove %s to generate a new identity",
			now.Format(time.RFC3339), leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339), filepath.Dir(certPath))
	}
	return &Identity{
		certificate: certificate,
		fingerprint: Fingerprint(certificate.Certificate[0]),
	}, nil
}

func generateIdentityPEM() (*Identity, []byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate private key: %w", err)
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate certificate serial: %w", err)
	}

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "LocalSend User",
			Organization: []string{"localsend-go"},
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create certificate: %w", err)
	}
	identity, err := identityFromDER(der, key)
	if err != nil {
		return nil, nil, nil, err
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal private key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return identity, certPEM, keyPEM, nil
}

func identityFromDER(der []byte, key *ecdsa.PrivateKey) (*Identity, error) {
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse generated certificate: %w", err)
	}
	return &Identity{
		certificate: tls.Certificate{
			Certificate: [][]byte{der},
			PrivateKey:  key,
			Leaf:        leaf,
		},
		fingerprint: Fingerprint(der),
	}, nil
}

// Fingerprint returns the uppercase hex SHA-256 of a certificate in DER form,
// matching the LocalSend HTTPS fingerprint format.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case os.IsNotExist(err):
		return false, nil
	default:
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()

	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		return err
	}
	return nil
}
