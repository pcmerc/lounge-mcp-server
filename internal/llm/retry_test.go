package llm

import (
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	for v, want := range map[string]time.Duration{"": 0, "3": 3 * time.Second, "0.5": 500 * time.Millisecond, "-1": 0, "soon": 0,
		"Sat, 07 Nov 2026 12:00:10 GMT": 10 * time.Second, "Sat, 07 Nov 2026 11:00:00 GMT": 0} {
		if got := retryAfter(v, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", v, got, want)
		}
	}
	for code, busy := range map[int]bool{429: true, 503: true, 529: true, 500: false, 400: false, 401: false} {
		if (&HTTPError{Status: code}).Busy() != busy {
			t.Errorf("HTTP %d busy = %v", code, !busy)
		}
	}
}
