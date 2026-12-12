package docreader

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPagesKept(t *testing.T) {
	html := `<html><body><div class="page"><p>One</p><script>x()</script></div>` +
		`<div class="page"></div><div class="page"><p>Three &amp; more</p></div></body></html>`
	if got := tikaPages(html); got != "One\f\fThree & more" {
		t.Fatalf("%q", got)
	}
	md := "# A\n\n<!-- image -->\n" + pageMark + "\n\n" + pageMark + "B\fC"
	if got := stripPlaceholders(md); got != "# A\n\n\n\f\n\n\fBC" {
		t.Fatalf("%q", got)
	}
}

func TestTikaAsksForPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("io.Copy: %v", err)
		}
		if r.Header.Get("Accept") == "text/html" {
			if _, err := w.Write([]byte(`<div class="page"><p>P1</p></div><div class="page"><p>P2</p></div>`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		if _, err := w.Write([]byte("plain")); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()
	s := Server{Kind: Tika, URL: srv.URL}
	if got, err := s.Read(t.Context(), "a.pdf", []byte("%PDF-1.4 x")); err != nil || got != "P1\fP2" {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ := s.Read(t.Context(), "a.doc", []byte("\xd0\xcf\x11\xe0")); got != "plain" {
		t.Fatalf("%q", got)
	}
	if _, err := CheckURL("http://user:pw@tika:9998"); err == nil {
		t.Fatal("credentials in the address")
	}
	if !strings.HasPrefix(pageMark, "<!--") {
		t.Fatal("the page mark must be a comment, so it's harmless if left in")
	}
}
