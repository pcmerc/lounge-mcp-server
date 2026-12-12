package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/websearch"
)

func TestResearch(t *testing.T) {
	websearch.AllowPrivate = true
	t.Cleanup(func() { websearch.AllowPrivate = false })
	var searches, pages atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/page/") {
			pages.Add(1)
			fmt.Fprintf(w, "<html><head><title>Page %s</title></head><body><p>%s</p><p>Under Civil Code 1946, a month-to-month commercial tenancy ends with 30 days notice.</p><p>%s</p></body></html>",
				r.URL.Path[6:], strings.Repeat("Unrelated filler about parking. ", 200), strings.Repeat("More filler. ", 200))
			return
		}
		n := searches.Add(1)
		if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{
			map[string]any{"title": fmt.Sprintf("Result %d-a", n), "url": fmt.Sprintf("%s/page/%da", srv.URL, n), "content": "snippet a"},
			map[string]any{"title": fmt.Sprintf("Result %d-b", n), "url": fmt.Sprintf("%s/page/%db", srv.URL, n), "content": "snippet b"},
		}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if strings.HasPrefix(req.Messages[0].Content, "You plan web research") {
			if strings.Contains(lastUser(req), "still missing") {
				return llm.ChatResponse{Content: "california commercial lease holdover rules"}
			}
			return llm.ChatResponse{Content: "1. california commercial lease notice period\n2. civil code 1946 commercial tenancy\n3. month to month lease termination california"}
		}
		return llm.ChatResponse{Content: "30 days [1]."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL, Pages: true}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Backend: "fake", WebSearch: WebAuto}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "saul"})

	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "research: how much notice to end a month-to-month commercial lease in California"})
	if err != nil {
		t.Fatal(err)
	}
	if searches.Load() != 4 || pages.Load() < 4 || pages.Load() > researchPages {
		t.Fatalf("%d searches, %d pages", searches.Load(), pages.Load())
	}
	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, "Civil Code 1946") || !strings.Contains(sys, "[1] Result 1-a") || !strings.Contains(sys, "Answer from these sources") {
		t.Fatalf("research not given to the bot: %s", sys)
	}
	if len(sys) > researchPages*(researchPageChars+300)+6000 { // a page is ~13,000 characters
		t.Fatalf("whole pages given instead of the passages that match (%d characters)", len(sys))
	}
	web, _ := json.Marshal(res.Replies[0].Data["web"])
	if !strings.Contains(string(web), `"research":true`) || !strings.Contains(string(web), "civil code 1946 commercial tenancy") {
		t.Fatalf("reply data %s", web)
	}
	// Abilities: the bot is told it can search (no more "I can't browse").
	if !strings.Contains(sys, "What you can do here") || !strings.Contains(sys, "You can search the web") {
		t.Fatalf("abilities missing: %s", sys)
	}
	// Without pages allowed: summaries only.
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	before := pages.Load()
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Backend: "fake", WebSearch: WebResearch}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "What is the notice period for commercial leases?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if pages.Load() != before {
		t.Fatal("read pages although the admin didn't allow it")
	}
	// Web search off for the bot: it says so instead of guessing.
	if _, err := svc.SaveBot(ctx, Bot{Name: "saul", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Can you search the web?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys := model.last().Messages[0].Content; !strings.Contains(sys, "You can't search the web in this chat") {
		t.Fatalf("%s", sys)
	}
}
