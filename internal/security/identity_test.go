package security

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateIdentityPersistsFingerprint(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint() != second.Fingerprint() {
		t.Fatalf("fingerprint changed: %s != %s", first.Fingerprint(), second.Fingerprint())
	}
	if len(first.Fingerprint()) != 64 {
		t.Fatalf("fingerprint = %q, want 64 hex characters", first.Fingerprint())
	}
	for _, name := range []string{certFileName, keyFileName} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}

	certificate := first.Certificate()
	if len(certificate.Certificate) == 0 || certificate.PrivateKey == nil {
		t.Fatal("identity has no usable certificate")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.ExtKeyUsage) != 2 {
		t.Errorf("extended key usages = %v, want server and client auth", leaf.ExtKeyUsage)
	}
	if Fingerprint(leaf.Raw) != first.Fingerprint() {
		t.Error("Fingerprint does not match the certificate DER")
	}
}

func TestLoadOrCreateIdentityRejectsIncompletePair(t *testing.T) {
	dir := t.TempDir()
	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: identity.Certificate().Certificate[0]})
	if err := os.WriteFile(filepath.Join(dir, certFileName), certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(dir); err == nil {
		t.Fatal("accepted a certificate without a private key")
	}
}

func TestGenerateIdentityIsEphemeral(t *testing.T) {
	first, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint() == second.Fingerprint() {
		t.Fatal("two generated identities share a fingerprint")
	}
}
