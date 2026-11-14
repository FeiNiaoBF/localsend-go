package discovery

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
		t.Fatalf("fingerprint length = %d, want 64 hex characters", len(first.Fingerprint()))
	}

	for _, name := range []string{certFileName, keyFileName} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}

	certificate := first.Certificate()
	if len(certificate.Certificate) == 0 || certificate.PrivateKey == nil {
		t.Fatal("identity does not carry a usable certificate")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.ExtKeyUsage) != 2 {
		t.Fatalf("extended key usages = %v, want server and client auth", leaf.ExtKeyUsage)
	}
}

func TestLoadOrCreateIdentityRejectsIncompletePair(t *testing.T) {
	dir := t.TempDir()
	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	certificate := identity.Certificate()
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	if err := os.WriteFile(filepath.Join(dir, certFileName), certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(dir); err == nil {
		t.Fatal("expected an error for a certificate without a private key")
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
