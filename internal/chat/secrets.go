package chat

import (
	"net/url"
	"strings"
)

// sameServer reports whether two addresses point at the same server (scheme,
// host and port). A saved password or API key is only kept for an edit that
// leaves the address alone: otherwise editing the address and leaving the
// key blank would send the saved key to the new address (audit M1).
func sameServer(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return a == b
	}
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// SameServer is sameServer for other packages.
func SameServer(a, b string) bool { return sameServer(a, b) }
