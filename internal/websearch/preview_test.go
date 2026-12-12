package websearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchPreview(t *testing.T) {
	AllowPrivate = true
	defer func() { AllowPrivate = false }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := w.Write([]byte(`<html><head><title>Fallback</title>
<meta content="Tides &amp; Times" property="og:title">
<meta name="description" content="  Today's   tides ">
<meta property='og:image' content='/img/card.png'>
</head><body><meta property="og:title" content="not this"></body></html>`)); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer srv.Close()
	p, err := FetchPreview(context.Background(), srv.URL+"/page")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Tides & Times" || p.Description != "Today's tides" || p.Image != srv.URL+"/img/card.png" {
		t.Fatalf("%+v", p)
	}
	AllowPrivate = false
	if _, err := FetchPreview(context.Background(), srv.URL); err == nil {
		t.Fatal("private address fetched")
	}
	if _, err := FetchPreview(context.Background(), "http://localhost/x"); err == nil {
		t.Fatal("localhost fetched")
	}
}
