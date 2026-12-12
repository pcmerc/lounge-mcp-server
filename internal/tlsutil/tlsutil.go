// Package tlsutil serves the Lounge over HTTPS, with either a certificate you
// provide (reloaded when the files change, e.g. after a Let's Encrypt
// renewal) or one made automatically for a home or office network.
//
// The automatic mode creates a small private certificate authority ("Lounge
// local CA") once, and a server certificate signed by it for this machine's
// names and addresses. Install the CA certificate on each device once and
// browsers trust the Lounge without warnings. The CA is name-constrained to
// private addresses and local names, so even if its key leaked it could not
// be used to impersonate public websites.
package tlsutil

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	CAFile        = "lounge-ca.crt"
	caKeyFile     = "lounge-ca.key"
	serverFile    = "lounge.crt"
	serverKeyFile = "lounge.key"

	caLifetime     = 10 * 365 * 24 * time.Hour
	serverLifetime = 397 * 24 * time.Hour // the most Apple devices accept
	renewBefore    = 30 * 24 * time.Hour
)

// Private address ranges and local name suffixes the CA may issue for.
var (
	privateNets = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16",
		"::1/128", "fc00::/7", "fe80::/10"}
	localSuffixes = []string{"localhost", "local", "lan", "home", "internal", "home.arpa", "localdomain"}
)

// Config is the server's TLS setup.
type Config struct {
	TLS *tls.Config
	// For automatic certificates: the CA certificate people install, and its
	// SHA-256 fingerprint for checking they got the right one.
	CAPEM         []byte
	CAFingerprint string
	Hosts         []string // names and addresses the certificate covers
	Own           bool     // a certificate the admin provided (not automatic)
}

func baseTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
}

// FromFiles serves a certificate the admin provides, reloading it when the
// files change.
func FromFiles(certFile, keyFile string) (*Config, error) {
	r := &reloader{cert: certFile, key: keyFile}
	if err := r.load(); err != nil {
		return nil, err
	}
	t := baseTLS()
	t.GetCertificate = r.get
	return &Config{TLS: t, Own: true}, nil
}

type reloader struct {
	cert, key string
	mu        sync.Mutex
	current   *tls.Certificate
	modTime   time.Time
	checked   time.Time
}

func (r *reloader) load() error {
	c, err := tls.LoadX509KeyPair(r.cert, r.key)
	if err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	fi, _ := os.Stat(r.cert)
	r.current = &c
	if fi != nil {
		r.modTime = fi.ModTime()
	}
	return nil
}

func (r *reloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.checked) > time.Minute {
		r.checked = time.Now()
		if fi, err := os.Stat(r.cert); err == nil && fi.ModTime().After(r.modTime) {
			_ = r.load() // keep serving the old one if the new files are half-written
		}
	}
	return r.current, nil
}

// Auto loads or creates the local CA and a server certificate in dir. hosts
// are extra names or addresses; this machine's own are always included.
func Auto(dir string, hosts []string) (*Config, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("tls: %w", err)
	}
	all := DefaultHosts(hosts)
	caCert, caKey, err := loadOrCreateCA(dir, all)
	if err != nil {
		return nil, err
	}
	cert, err := loadOrCreateServer(dir, caCert, caKey, all)
	if err != nil {
		return nil, err
	}
	t := baseTLS()
	t.Certificates = []tls.Certificate{cert}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caCert.Raw})
	return &Config{TLS: t, CAPEM: caPEM, CAFingerprint: Fingerprint(caCert.Raw), Hosts: all}, nil
}

// Fingerprint is a certificate's SHA-256 fingerprint, as browsers show it.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var b strings.Builder
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

// DefaultHosts is extra plus localhost, this machine's name, and its
// addresses, without duplicates.
func DefaultHosts(extra []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(h string) {
		h = strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
		if h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	for _, h := range extra {
		add(h)
	}
	add("localhost")
	add("127.0.0.1")
	add("::1")
	if name, err := os.Hostname(); err == nil && name != "" {
		name = strings.ToLower(name)
		add(name)
		if !strings.Contains(name, ".") {
			add(name + ".local")
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
				add(ipn.IP.String())
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return net.ParseIP(out[i]) == nil && net.ParseIP(out[j]) != nil })
	return out
}

// ---------------------------------------------------------------- CA

func loadOrCreateCA(dir string, hosts []string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPath, keyPath := filepath.Join(dir, CAFile), filepath.Join(dir, caKeyFile)
	if cert, key, err := loadPair(certPath, keyPath); err == nil && time.Until(cert.NotAfter) > renewBefore {
		return cert, key, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("tls: reading the local CA in %s: %w (delete both %s files to start over)", dir, err, "lounge-ca")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	permittedDNS := append([]string{}, localSuffixes...)
	var permittedIPs []*net.IPNet
	for _, n := range privateNets {
		_, ipn, _ := net.ParseCIDR(n)
		permittedIPs = append(permittedIPs, ipn)
	}
	// Names given now (e.g. lounge.example.com on a LAN DNS) are allowed too.
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if !inNets(ip, permittedIPs) {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				permittedIPs = append(permittedIPs, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			}
		} else if !coveredBy(h, permittedDNS) {
			permittedDNS = append(permittedDNS, h)
		}
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:                serial(),
		Subject:                     pkix.Name{CommonName: "Lounge local CA (" + host + ")", Organization: []string{"Lounge"}},
		NotBefore:                   time.Now().Add(-time.Hour),
		NotAfter:                    time.Now().Add(caLifetime),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         permittedDNS,
		PermittedIPRanges:           permittedIPs,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	if err := writePair(certPath, keyPath, der, key); err != nil {
		return nil, nil, err
	}
	cert, _ := x509.ParseCertificate(der)
	return cert, key, nil
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func coveredBy(name string, domains []string) bool {
	for _, d := range domains {
		if name == d || strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- server certificate

func loadOrCreateServer(dir string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, hosts []string) (tls.Certificate, error) {
	certPath, keyPath := filepath.Join(dir, serverFile), filepath.Join(dir, serverKeyFile)
	if cert, key, err := loadPair(certPath, keyPath); err == nil && reusable(cert, ca, hosts) {
		return tls.Certificate{Certificate: [][]byte{cert.Raw, ca.Raw}, PrivateKey: key, Leaf: cert}, nil
	}
	// Only names the CA may vouch for go in the certificate.
	var dns []string
	var ips []net.IP
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if inNets(ip, ca.PermittedIPRanges) {
				ips = append(ips, ip)
			}
		} else if coveredBy(h, ca.PermittedDNSDomains) {
			dns = append(dns, h)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	cn := "localhost"
	if len(dns) > 0 {
		cn = dns[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: cn, Organization: []string{"Lounge"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(serverLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := writePair(certPath, keyPath, der, key); err != nil {
		return tls.Certificate{}, err
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der, ca.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

// reusable: signed by this CA, not expiring soon, and covering every host
// the CA can vouch for.
func reusable(cert, ca *x509.Certificate, hosts []string) bool {
	if cert.CheckSignatureFrom(ca) != nil || time.Until(cert.NotAfter) < renewBefore {
		return false
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if inNets(ip, ca.PermittedIPRanges) && !hasIP(cert.IPAddresses, ip) {
				return false
			}
		} else if coveredBy(h, ca.PermittedDNSDomains) && !hasName(cert.DNSNames, h) {
			return false
		}
	}
	return true
}

func hasIP(list []net.IP, ip net.IP) bool {
	for _, x := range list {
		if x.Equal(ip) {
			return true
		}
	}
	return false
}

func hasName(list []string, n string) bool {
	for _, x := range list {
		if strings.EqualFold(x, n) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- files

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n
}

func writePair(certPath, keyPath string, der []byte, key *ecdsa.PrivateKey) error {
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	return nil
}

func loadPair(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cblock, _ := pem.Decode(cb)
	kblock, _ := pem.Decode(kb)
	if cblock == nil || kblock == nil {
		return nil, nil, errors.New("not PEM")
	}
	cert, err := x509.ParseCertificate(cblock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kblock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !pub.Equal(&key.PublicKey) {
		return nil, nil, errors.New("certificate and key don't match")
	}
	return cert, key, nil
}

// SameCA reports whether pemData is the CA certificate in use (used by tests
// and the download endpoint).
func (c *Config) SameCA(pemData []byte) bool { return bytes.Equal(pemData, c.CAPEM) }
