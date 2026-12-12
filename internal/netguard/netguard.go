// Package netguard checks addresses admins give the server for its backends
// (model providers, generators, voice and speech servers, web search, email).
//
// Backends are often on the local network, so private addresses are fine.
// What's refused are addresses no backend lives at but that hold secrets:
// cloud metadata services (169.254.169.254 and friends, which hand out the
// machine's cloud credentials) and other link-local or unspecified
// addresses (audit L7).
package netguard

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

var metadataNames = map[string]bool{
	"metadata": true, "metadata.google.internal": true, "metadata.goog": true,
	"instance-data": true, "instance-data.ec2.internal": true, "metadata.azure.internal": true,
	"metadata.tencentyun.com": true, "100.100.100.200": true,
}

// CheckHost refuses a host name or address that can't be a backend.
func CheckHost(host string) error {
	h := strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if metadataNames[h] {
		return fmt.Errorf("%s is a cloud metadata service, not a backend", host)
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		ip = ip.Unmap()
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
			ip == netip.MustParseAddr("fd00:ec2::254") {
			return fmt.Errorf("%s is a link-local or special address, not a backend", host)
		}
	}
	return nil
}

// CheckURL is CheckHost for an http(s) address.
func CheckURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil // the caller's own validation reports malformed addresses
	}
	return CheckHost(u.Hostname())
}
