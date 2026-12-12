package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mcpserver/internal/memory"
)

// fakeEmbeddings: words that mean the same thing land on the same number.
func fakeEmbeddings(t *testing.T, calls *atomic.Int64) string {
	groups := map[string]int{"car": 0, "automobile": 0, "vehicle": 0, "sedan": 0, "dog": 1, "puppy": 1, "hound": 1}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Input []string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("json.NewDecoder(r.Body).Decode: %v", err)
		}
		out := make([][]float32, len(req.Input))
		for i, s := range req.Input {
			v := make([]float32, 16)
			v[15] = 0.05
			for _, tok := range memory.Tokenize(s) {
				if g, ok := groups[tok]; ok {
					v[g]++
				} else {
					v[2+len(tok)%12] += 0.15
				}
			}
			out[i] = v
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"embeddings": out}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSearchByMeaning(t *testing.T) {
	model := counting(false)
	svc, _ := filesService(t, model)
	ctx := t.Context()
	var calls atomic.Int64
	url := fakeEmbeddings(t, &calls)
	if _, err := svc.SaveProvider(ctx, Provider{Name: "local", Kind: "ollama", BaseURL: url}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveSemanticSettings(ctx, SemanticConfig{Provider: "nope", Model: "m"}, false); err == nil {
		t.Fatal("a missing provider accepted")
	}
	if n, err := svc.TestSemantic(ctx, SemanticConfig{Provider: "local", Model: "m"}); err != nil || n != 16 {
		t.Fatal(n, err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "t", Users: []Participant{{ID: "ann"}}})
	no := false
	for _, s := range []string{"I bought a new automobile yesterday", "the puppy chewed my shoes", "lunch at noon?", "meeting notes are in the drive"} {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: s, Reply: &no}); err != nil {
			t.Fatalf("svc.Send: %v", err)
		}
	}
	// Without a model: words only, and "car" matches nothing.
	hits, _ := svc.SearchMessages(ctx, SearchQuery{Query: "car", ConversationID: conv.ID})
	for _, h := range hits {
		if strings.Contains(h.Content, "automobile") {
			t.Fatal("found by meaning without a model")
		}
	}
	if _, err := svc.SaveSemanticSettings(ctx, SemanticConfig{Provider: "local", Model: "m"}, false); err != nil {
		t.Fatal(err)
	}
	hits, err := svc.SearchMessages(ctx, SearchQuery{Query: "car", ConversationID: conv.ID, Limit: 3})
	if err != nil || len(hits) == 0 || !strings.Contains(hits[0].Content, "automobile") {
		t.Fatalf("%v %+v", err, hits)
	}
	hits, _ = svc.SearchMessages(ctx, SearchQuery{Query: "my dog", ParticipantKind: KindUser, ParticipantID: "ann"})
	if len(hits) == 0 || !strings.Contains(hits[0].Content, "puppy") {
		t.Fatalf("%+v", hits)
	}
	// Vectors are kept: searching again embeds only the question.
	before := calls.Load()
	if _, err := svc.SearchMessages(ctx, SearchQuery{Query: "vehicle", ConversationID: conv.ID}); err != nil {
		t.Fatalf("svc.SearchMessages: %v", err)
	}
	if calls.Load()-before != 1 {
		t.Fatalf("%d embedding calls for a repeat search", calls.Load()-before)
	}

	// A bot's library: the passage that means the same thing.
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	long := strings.Repeat("General remarks about the company picnic and parking. ", 80) +
		"Every sedan in the fleet gets new tires each spring. " + strings.Repeat("More about the office plants. ", 60)
	if _, err := svc.AddLibraryDocument(ctx, "kai", "fleet.txt", "ann", []byte(long)); err != nil {
		t.Fatal(err)
	}
	conv2, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv2.ID, User: Participant{ID: "ann"}, Content: "When does my car get tyres?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys := model.last().Messages[0].Content; !strings.Contains(sys, "Every sedan in the fleet") {
		t.Fatalf("the bot didn't get the passage: %s", sys)
	}

	// Deleting a message deletes its vector; a new model starts over.
	m := hits[0]
	key := textKey(messageEmbedScope(m.ConversationID), m.Content)
	if _, ok := svc.recGet(recEmbed, key); !ok {
		t.Fatal("no vector kept")
	}
	if _, err := svc.DeleteMessage(ctx, m.ConversationID, m.ID); err != nil {
		t.Fatalf("svc.DeleteMessage: %v", err)
	}
	if _, ok := svc.recGet(recEmbed, key); ok {
		t.Fatal("the vector outlived its message")
	}
	if _, err := svc.SaveSemanticSettings(ctx, SemanticConfig{Provider: "local", Model: "other"}, false); err != nil {
		t.Fatalf("svc.SaveSemanticSettings: %v", err)
	}
	time.Sleep(50 * time.Millisecond) // background embeddings finish
	if _, err := svc.SaveSemanticSettings(ctx, SemanticConfig{Provider: "local", Model: "third"}, false); err != nil {
		t.Fatalf("svc.SaveSemanticSettings: %v", err)
	}
	if n := len(svc.recEntries(recEmbed, "")); n != 0 {
		t.Fatalf("%d vectors from the old model kept", n)
	}
	if _, err := svc.SaveSemanticSettings(ctx, SemanticConfig{}, true); err != nil {
		t.Fatalf("svc.SaveSemanticSettings: %v", err)
	}
	if svc.SemanticOn() {
		t.Fatal("still on")
	}
}
