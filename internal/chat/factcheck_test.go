package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/websearch"
)

func TestCheckSources(t *testing.T) {
	ev := "Research for this reply.\n[1] Lease rules\nhttps://a.example\nFrom the page:\nUnder Civil Code 1946, a month-to-month commercial tenancy ends with 30 days notice.\n" +
		"\n[2] Other\nhttps://b.example\n\n[Lease Guide, page 4]\nThe tenant must give written notice before vacating the premises.\n" +
		"Ann: what did the guide say about \"keys returned on the last day of the tenancy\"?"
	c := checkSources(`It's 30 days [1][2], and the guide says "The tenant must give written notice before vacating" [Lease Guide, page 4].`, ev)
	if c == nil || c.Checked != 4 || c.problems() != 0 {
		t.Fatalf("all good: %+v", c)
	}
	c = checkSources(`Per [7] and [Lease Guide, page 40], "tenants may leave without any notice at all" … see [1](https://a.example).`, ev)
	if c == nil || strings.Join(c.Refs, " ") != "[7] [Lease Guide, page 40]" || len(c.Quotes) != 1 {
		t.Fatalf("made up: %+v", c)
	}
	// Quoting the conversation, and a quote with words left out, are fine.
	if c := checkSources(`You asked about "keys returned on the last day of the tenancy". And: "a month-to-month commercial tenancy … 30 days notice".`, ev); c == nil || c.problems() != 0 {
		t.Fatalf("quotes: %+v", c)
	}
	if checkSources("Nothing cited here, just talk.", ev) != nil {
		t.Fatal("nothing to check")
	}
}

// A reply citing a source it wasn't given is marked.
func TestReplyCitationsChecked(t *testing.T) {
	websearch.AllowPrivate = true
	t.Cleanup(func() { websearch.AllowPrivate = false })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"title": "Weather today", "url": "https://w.example/x", "content": "Sunny, 72F in Seattle."}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if strings.Contains(req.Messages[0].Content, "decide whether a chat reply needs a web search") {
			return llm.ChatResponse{Content: "weather seattle today"}
		}
		return llm.ChatResponse{Content: "Sunny and 72F [1], with rain tonight [3]."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "w", Backend: "fake", WebSearch: WebAuto, WebOnly: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "w"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "What's the weather in Seattle today?"})
	if err != nil || len(res.Replies) != 1 {
		t.Fatal(res, err)
	}
	c, _ := json.Marshal(res.Replies[0].Data["source_check"])
	if !strings.Contains(string(c), `"refs":["[3]"]`) || !strings.Contains(string(c), `"checked":2`) {
		t.Fatalf("source check: %s", c)
	}
	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, "only from what web searches find") || !strings.Contains(sys, "Answer from these results only") {
		t.Fatalf("web-only rules missing: %s", sys)
	}
	// No search configured result: a reply with no sources isn't checked.
	if _, err := svc.SaveBot(ctx, Bot{Name: "w", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "tell me a story"})
	if res.Replies[0].Data["source_check"] != nil {
		t.Fatal("checked a reply that had no sources")
	}
}

func TestDoubleCheck(t *testing.T) {
	websearch.AllowPrivate = true
	t.Cleanup(func() { websearch.AllowPrivate = false })
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/page/") {
			fmt.Fprint(w, "<html><head><title>Eiffel Tower facts</title></head><body><p>The Eiffel Tower was completed in 1889 and is 330 metres tall.</p></body></html>")
			return
		}
		q := r.URL.Query().Get("q")
		if err := json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"title": "About: " + q, "url": srv.URL + "/page/" + fmt.Sprint(len(q)), "content": "The tower was completed in 1889."}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		switch {
		case strings.Contains(req.Messages[0].Content, "pick out factual claims"):
			return llm.ChatResponse{Content: "1. The Eiffel Tower was completed in 1889.\n2. The Eiffel Tower is 500 metres tall.\n3. Gustave Eiffel had a secret apartment at the top."}
		case strings.Contains(req.Messages[0].Content, "careful fact-checker"):
			return llm.ChatResponse{Content: "1 | supported | [1] | Completed in 1889.\n2 | contradicted | [2] | It's 330 metres.\n3 | supported | | sounds right"}
		}
		return llm.ChatResponse{Content: "The Eiffel Tower was finished in 1889 and stands 500 metres tall. Eiffel kept a secret apartment at the top."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "guide", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "guide"})
	res, _ := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "tell me about the Eiffel Tower"})
	msg := res.Replies[0]
	if err := svc.CheckFacts(ctx, conv.ID, msg.ID, "ann"); err == nil || !strings.Contains(err.Error(), "web search") {
		t.Fatalf("no web search: %v", err)
	}
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL, Pages: true}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	if err := svc.CheckFacts(ctx, conv.ID, msg.ID, "ann"); err != nil {
		t.Fatal(err)
	}
	var fc FactCheck
	for i := 0; i < 100; i++ {
		m, _ := svc.store.GetMessage(ctx, conv.ID, msg.ID)
		b, _ := json.Marshal(m.Data["check"])
		if err := json.Unmarshal(b, &fc); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		if fc.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if fc.Status != "done" || len(fc.Claims) != 3 || fc.By != "ann" {
		t.Fatalf("%+v", fc)
	}
	if fc.Claims[0].Verdict != VerdictSupported || fc.Claims[1].Verdict != VerdictContradicted || fc.Claims[1].Note != "It's 330 metres." {
		t.Fatalf("verdicts: %+v", fc.Claims)
	}
	if fc.Claims[2].Verdict != VerdictUnverified { // "supported" with no source isn't
		t.Fatalf("unsourced verdict kept: %+v", fc.Claims[2])
	}
	if len(fc.Sources) != 2 || fc.Sources[0].N != 1 {
		t.Fatalf("sources: %+v", fc.Sources)
	}
	// Not for people's messages.
	if err := svc.CheckFacts(ctx, conv.ID, res.Message.ID, "ann"); err == nil {
		t.Fatal("checked a person's message")
	}
}
