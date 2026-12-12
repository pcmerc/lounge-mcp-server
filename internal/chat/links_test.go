package chat

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/websearch"
)

func TestRepairLinks(t *testing.T) {
	known := []string{
		"https://www.verizon.com/security/research-lab/2022-cybersecurity-survey",
		"https://en.wikipedia.org/wiki/Phishing_(computing)",
		"https://tides.example/santa-cruz",
	}
	for in, want := range map[string]string{
		// split by a space, then the list goes on
		"3. Verizon - https://www.verizon.com/security/research lab/2022-cybersecurity-survey\n4. Next": "3. Verizon - https://www.verizon.com/security/research-lab/2022-cybersecurity-survey\n4. Next",
		// spaces in two places, sentence full stop kept
		"See https://www.verizon.com/security/research lab/2022 cybersecurity-survey.": "See https://www.verizon.com/security/research-lab/2022-cybersecurity-survey.",
		// ordinary words after a correct link are left alone
		"Try https://tides.example/santa-cruz and the harbour office.": "Try https://tides.example/santa-cruz and the harbour office.",
		// http, no www, trailing slash: put back as given
		"(http://verizon.com/security/research_lab/2022-cybersecurity-survey/)": "(https://www.verizon.com/security/research-lab/2022-cybersecurity-survey)",
		"[Wiki](https://en.wikipedia.org/wiki/Phishing_(computing))":            "[Wiki](https://en.wikipedia.org/wiki/Phishing_(computing))",
		// unknown links are untouched
		"https://made.up/page here": "https://made.up/page here",
	} {
		if got := repairLinks(in, known); got != want {
			t.Errorf("repairLinks(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"https://a.example/x.":          "https://a.example/x",
		"https://a.example/Foo_(bar)":   "https://a.example/Foo_(bar)",
		"https://a.example/x)":          "https://a.example/x",
		"https://a.example/x?q=1&b=2).": "https://a.example/x?q=1&b=2",
	} {
		if got := trimLink(in); got != want {
			t.Errorf("trimLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinksInReplies(t *testing.T) {
	var hits atomic.Int32
	srv := fakeSearXNG(t, &hits)
	reply := ""
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if strings.HasPrefix(req.Messages[0].Content, "You decide whether") {
			return llm.ChatResponse{Content: "Query: santa cruz tides"}
		}
		return llm.ChatResponse{Content: reply}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake", WebSearch: WebAuto}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})

	var checked []string
	var checkedMu sync.Mutex
	checkLink = func(_ context.Context, u string, _ time.Duration) string {
		checkedMu.Lock()
		checked = append(checked, u)
		checkedMu.Unlock()
		switch {
		case strings.Contains(u, "real.example"):
			return websearch.LinkOK
		case strings.Contains(u, "made-up.example"):
			return websearch.LinkBroken
		}
		return websearch.LinkUnknown
	}
	t.Cleanup(func() { checkLink = websearch.CheckLink })

	reply = "Tides: https://tides.example/santa cruz. Also https://real.example/a, https://made-up.example/b and https://shy.example/c."
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "When is high tide in Santa Cruz today?"})
	if err != nil {
		t.Fatal(err)
	}
	m := res.Replies[0]
	if !strings.Contains(m.Content, "https://tides.example/santa-cruz.") {
		t.Fatalf("not repaired: %s", m.Content)
	}
	links := linkMap(t, m.Data["links"])
	if links["https://tides.example/santa-cruz"] != LinkFromSearch || links["https://real.example/a"] != LinkChecked ||
		links["https://made-up.example/b"] != LinkBroken || links["https://shy.example/c"] != LinkUnchecked {
		t.Fatalf("links: %v", links)
	}
	if len(checked) != 3 {
		t.Fatalf("checked %v (search results needn't be checked)", checked)
	}
	if sys := model.reqs[len(model.reqs)-1].Messages[0].Content; !strings.Contains(sys, "copy it exactly") || !strings.Contains(sys, "copy its address exactly") {
		t.Fatalf("no link instructions: %s", sys)
	}

	// Later replies still know the earlier search's links; checking can be off.
	if _, err := svc.SaveWebSearchConfig(ctx, websearch.Config{Provider: websearch.ProviderSearXNG, URL: srv.URL, NoLinkCheck: true}, false); err != nil {
		t.Fatalf("svc.SaveWebSearchConfig: %v", err)
	}
	checked = nil
	reply = "Again: https://tides.example/santa  cruz and https://real.example/a"
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "thanks"})
	links = linkMap(t, res.Replies[0].Data["links"])
	if len(checked) != 0 || links["https://real.example/a"] != LinkUnchecked {
		t.Fatalf("checking off: %v %v", checked, links)
	}
}

func linkMap(t *testing.T, v any) map[string]string {
	t.Helper()
	out := map[string]string{}
	switch m := v.(type) {
	case map[string]string:
		return m
	case map[string]any:
		for k, x := range m {
			out[k], _ = x.(string)
		}
		return out
	}
	t.Fatalf("no links in %#v", v)
	return nil
}
