package tlsutil

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestAutoCertificates(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Auto(dir, []string{"lounge.home.arpa", "192.168.1.50"})
	if err != nil {
		t.Fatal(err)
	}
	leaf := cfg.TLS.Certificates[0].Leaf
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cfg.CAPEM)
	for _, name := range []string{"localhost", "127.0.0.1", "lounge.home.arpa", "192.168.1.50"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fi, _ := os.Stat(filepath.Join(dir, "lounge-ca.key")); fi == nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 { // Windows: no Unix modes
		t.Error("CA key should be private (0600)")
	}

	// The CA can't vouch for public websites, even with its key.
	caCert, caKey, err := loadPair(filepath.Join(dir, CAFile), filepath.Join(dir, caKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	evil := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "www.google.com"},
		DNSNames: []string{"www.google.com"}, IPAddresses: []net.IP{net.ParseIP("8.8.8.8")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, evil, caCert, &caKey.PublicKey, caKey)
	forged, _ := x509.ParseCertificate(der)
	if _, err := forged.Verify(x509.VerifyOptions{Roots: pool, DNSName: "www.google.com"}); err == nil {
		t.Fatal("the local CA could vouch for a public site")
	}

	// Restarting reuses everything; a new host gets a new certificate from the same CA.
	again, _ := Auto(dir, []string{"lounge.home.arpa", "192.168.1.50"})
	if again.CAFingerprint != cfg.CAFingerprint || !again.TLS.Certificates[0].Leaf.Equal(leaf) {
		t.Fatal("certificates were remade without reason")
	}
	more, _ := Auto(dir, []string{"lounge.home.arpa", "192.168.1.50", "10.0.0.7"})
	if more.CAFingerprint != cfg.CAFingerprint || more.TLS.Certificates[0].Leaf.Equal(leaf) {
		t.Fatal("new host should give a new certificate from the same CA")
	}
	if _, err := more.TLS.Certificates[0].Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "10.0.0.7"}); err != nil {
		t.Fatal(err)
	}
}
