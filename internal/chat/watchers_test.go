package chat

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestFeedsAndWatchers(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "news", Backend: "echo"}); err != nil {
		t.Fatal(err)
	}
	conv, err := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "News", CreatedBy: "ann", Users: []Participant{{ID: "ann"}}, Bots: []string{"news"}})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	items := []string{"one"}
	page := "Welcome. Prices are stable."
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/page" {
			fmt.Fprintf(w, "<html><head><title>Status</title></head><body><p>%s</p></body></html>", page)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<?xml version="1.0"?><!DOCTYPE rss [<!ENTITY x SYSTEM "file:///etc/passwd">]><rss version="2.0"><channel><title>Acme blog</title>`)
		for i, it := range items {
			fmt.Fprintf(w, `<item><title>Post %s [click](javascript:x)</title><link>https://acme.example/%s</link><guid>%s</guid><description>&lt;b&gt;Body&lt;/b&gt; of %s</description><pubDate>Mon, 0%d Dec 2026 10:00:00 +0000</pubDate></item>`, it, it, it, it, i+1)
		}
		fmt.Fprint(w, `</channel></rss>`)
	}))
	defer srv.Close()
	// The real client refuses this server: it's on this machine.
	w0, err := svc.SaveWatch(ctx, Watch{Kind: "feed", ConvID: conv.ID, URL: srv.URL + "/feed", Bot: "news", Every: 60}, "ann")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckWatch(ctx, w0.ID); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("a local address was fetched: %v", err)
	}
	old := watchHTTP
	watchHTTP = func(bool) *http.Client { return srv.Client() }
	defer func() { watchHTTP = old }()

	posts := func() []string {
		msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{Limit: 100})
		var out []string
		for _, m := range msgs {
			if m.AuthorID == "news" {
				out = append(out, m.Content)
			}
		}
		return out
	}
	if err := svc.CheckWatch(ctx, w0.ID); err != nil {
		t.Fatal(err)
	}
	if p := posts(); len(p) != 1 || !strings.Contains(p[0], "Post one") || strings.Contains(p[0], "](javascript") || strings.Contains(p[0], "<b>") {
		t.Fatalf("%q", p)
	}
	mu.Lock()
	items = []string{"three", "two", "one"}
	mu.Unlock()
	if err := svc.CheckWatch(ctx, w0.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	}
	if p := posts(); len(p) != 3 || !strings.Contains(p[1], "Post three") || !strings.Contains(p[2], "Post two") {
		t.Fatalf("%q", p)
	}
	if err := svc.CheckWatch(ctx, w0.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	} // nothing new
	if len(posts()) != 3 {
		t.Fatal("posted twice")
	}
	// A page: a change is posted; then words.
	pw, err := svc.SaveWatch(ctx, Watch{Kind: "page", Mode: "change", ConvID: conv.ID, URL: srv.URL + "/page", Bot: "news", Every: 60}, "ann")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckWatch(ctx, pw.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	}
	if len(posts()) != 3 {
		t.Fatal("the first look posted")
	}
	mu.Lock()
	page = "Welcome. Prices went up 5%."
	mu.Unlock()
	if err := svc.CheckWatch(ctx, pw.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	}
	if p := posts(); len(p) != 4 || !strings.Contains(p[3], "changed") || !strings.Contains(p[3], "went up") {
		t.Fatalf("%q", p)
	}
	ww, _ := svc.SaveWatch(ctx, Watch{Kind: "page", Mode: "words", Words: []string{"recall"}, ConvID: conv.ID, URL: srv.URL + "/page", Bot: "news", Every: 60}, "ann")
	if err := svc.CheckWatch(ctx, ww.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	}
	mu.Lock()
	page = "Welcome. A recall was announced."
	mu.Unlock()
	if err := svc.CheckWatch(ctx, ww.ID); err != nil {
		t.Fatalf("svc.CheckWatch: %v", err)
	}
	if p := posts(); !strings.Contains(p[len(p)-1], "now mentions recall") {
		t.Fatalf("%q", p[len(p)-1])
	}
	if _, err := svc.SaveWatch(ctx, Watch{Kind: "feed", ConvID: conv.ID, URL: "file:///etc/passwd", Bot: "news", Every: 60}, "ann"); err == nil {
		t.Fatal("a file address accepted")
	}
	if _, err := svc.SaveWatch(ctx, Watch{Kind: "feed", ConvID: conv.ID, URL: srv.URL, Bot: "nobody", Every: 60}, "ann"); err == nil {
		t.Fatal("a bot not in the room accepted")
	}
	_ = context.Background
}

func TestKeywordAlerts(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	for _, u := range []string{"ann", "bo"} {
		if _, err := svc.CreateUser(ctx, User{ID: u, DisplayName: u}); err != nil {
			t.Fatalf("svc.CreateUser: %v", err)
		}
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", CreatedBy: "ann", Users: []Participant{{ID: "ann"}, {ID: "bo"}}})
	if _, err := svc.SaveAlerts(ctx, "bo", []string{"launch date", "Q4"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveAlerts(ctx, "bo", []string{strings.Repeat("x", 80)}); err == nil {
		t.Fatal("a long phrase accepted")
	}
	no := false
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "The Launch Date moved to May", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "q4x isn't a match", Reply: &no}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	list, _ := svc.Activities("bo")
	if len(list) != 1 || list[0].Kind != ActKeyword {
		t.Fatalf("%+v", list)
	}
	if a, _ := svc.Activities("ann"); len(a) != 0 {
		t.Fatal("ann was alerted for nothing")
	}
}
