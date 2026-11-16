package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestVerifySelfSigned(t *testing.T) {
	now := time.Now()

	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	valid, err := x509.ParseCertificate(identity.Certificate().Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	expired, _ := newTestCertificate(t, now.Add(-2*time.Hour), now.Add(-time.Hour), nil, nil)

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caSigned, _ := newTestCertificate(t, now.Add(-time.Hour), now.Add(time.Hour), ca, caKey)

	tests := []struct {
		name    string
		cert    *x509.Certificate
		wantErr bool
	}{
		{name: "valid self-signed", cert: valid},
		{name: "expired self-signed", cert: expired, wantErr: true},
		{name: "CA signed", cert: caSigned, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := VerifySelfSigned(test.cert)
			if (err != nil) != test.wantErr {
				t.Fatalf("VerifySelfSigned() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}

func TestPinnedClientTLSConfig(t *testing.T) {
	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	valid, err := x509.ParseCertificate(identity.Certificate().Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	expired, _ := newTestCertificate(t, now.Add(-2*time.Hour), now.Add(-time.Hour), nil, nil)

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "pin test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caSigned, _ := newTestCertificate(t, now.Add(-time.Hour), now.Add(time.Hour), ca, caKey)

	tests := []struct {
		name        string
		fingerprint string
		cert        *x509.Certificate
		wantErr     bool
	}{
		{name: "matching fingerprint", fingerprint: Fingerprint(valid.Raw), cert: valid},
		{name: "mismatched fingerprint", fingerprint: strings.Repeat("0", 64), cert: valid, wantErr: true},
		{name: "expired certificate", fingerprint: Fingerprint(expired.Raw), cert: expired, wantErr: true},
		{name: "CA signed certificate", fingerprint: Fingerprint(caSigned.Raw), cert: caSigned, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := PinnedClientTLSConfig(identity, test.fingerprint)
			err := config.VerifyConnection(tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{test.cert},
			})
			if (err != nil) != test.wantErr {
				t.Fatalf("VerifyConnection() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}

func newTestCertificate(t *testing.T, notBefore, notAfter time.Time, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "test certificate"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	if parent == nil {
		parent = template
		parentKey = key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return certificate, key
}
