package tlsutil

import (
	"crypto/x509"
	"testing"
)

func TestEnsureCertificateCreatesThenReuses(t *testing.T) {
	dir := t.TempDir()
	cert, created, err := EnsureCertificate(dir, []string{"localhost", "192.168.1.5"})
	if err != nil || !created {
		t.Fatalf("first run: created=%v err=%v", created, err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.VerifyHostname("192.168.1.5"); err != nil {
		t.Errorf("certificate does not cover the IP: %v", err)
	}
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Errorf("certificate does not cover localhost: %v", err)
	}

	again, created, err := EnsureCertificate(dir, nil)
	if err != nil || created {
		t.Fatalf("second run: created=%v err=%v", created, err)
	}
	if Fingerprint(again) != Fingerprint(cert) {
		t.Error("second run returned a different certificate")
	}
}
