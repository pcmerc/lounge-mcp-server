package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mcpserver/internal/llm"
)

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + what)
}

func TestLearningFromRoomsAndRatings(t *testing.T) {
	var mu sync.Mutex
	var reflections []string
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys := req.Messages[0].Content
		if strings.Contains(sys, "decide what you should do differently") {
			mu.Lock()
			reflections = append(reflections, lastUser(req))
			mu.Unlock()
			if strings.Contains(lastUser(req), "didn't like") {
				return llm.ChatResponse{Content: `["Give the recipe steps as a numbered list."]`}
			}
			return llm.ChatResponse{Content: "Here you go:\n[\"Keep replies under 80 words.\", \"keep replies under 80 words\", \"Ask one question back.\"]"}
		}
		return llm.ChatResponse{Content: "Sure."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "chef", Backend: "fake", Learning: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Kitchen", CreatedBy: "ann",
		Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"chef"}})
	dm, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "bo"}, Participant{Kind: KindBot, ID: "chef"})
	for i := 0; i < learnEvery; i++ {
		if _, err := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "how do I make risotto, Ann here?"}); err != nil {
			t.Fatalf("svc.Send: %v", err)
		}
		if _, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "bo", Name: "Bo"}, Content: "secret family recipe"}); err != nil {
			t.Fatalf("svc.Send: %v", err)
		}
	}
	waitUntil(t, "a reflection", func() bool { return svc.PendingLessons("chef") == 2 })
	mu.Lock()
	if len(reflections) != 1 || strings.Contains(reflections[0], "secret family") || strings.Contains(reflections[0], "Ann:") {
		t.Fatalf("reflected on: %q", reflections)
	}
	mu.Unlock()

	// Pending lessons aren't used; approved ones are.
	l, _ := svc.LessonsFor(ctx, "chef")
	if l.Lessons[0].Status != LessonPending || l.Lessons[0].Source != "reflection" {
		t.Fatalf("lessons: %+v", l)
	}
	if strings.Contains(svc.lessonsContext(Bot{Name: "chef"}), "80 words") {
		t.Fatal("pending lesson used")
	}
	if _, err := svc.SaveLesson(ctx, "chef", Lesson{ID: l.Lessons[0].ID, Text: "Keep replies under 100 words."}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "and paella?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys := model.reqs[len(model.reqs)-1].Messages[0].Content; !strings.Contains(sys, "Lessons from your past conversations") || !strings.Contains(sys, "under 100 words") || strings.Contains(sys, "Ask one question") {
		t.Fatalf("prompt: %s", sys)
	}

	// Ratings: 👍 without a note only counts; 👎 suggests a lesson; not in direct chats.
	hist, _ := svc.store.ListMessages(ctx, room.ID, MessageQuery{Limit: 1})
	reply := hist[len(hist)-1]
	if err := svc.RateReply(ctx, RateParams{ConversationID: room.ID, MessageID: reply.ID, UserID: "ann", Rating: "up"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RateReply(ctx, RateParams{ConversationID: room.ID, MessageID: reply.ID, UserID: "ann", Rating: "down", Note: "I wanted steps"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a feedback lesson", func() bool { return svc.PendingLessons("chef") == 2 })
	l, _ = svc.LessonsFor(ctx, "chef")
	if l.Up != 1 || l.Down != 1 || l.Lessons[len(l.Lessons)-1].Source != "feedback" {
		t.Fatalf("after ratings: %+v", l)
	}
	dmHist, _ := svc.store.ListMessages(ctx, dm.ID, MessageQuery{Limit: 1})
	if err := svc.RateReply(ctx, RateParams{ConversationID: dm.ID, MessageID: dmHist[0].ID, UserID: "bo", Rating: "down"}); err == nil {
		t.Fatal("rated in a direct chat without learn_direct")
	}

	// Manual lessons, removal, and a deleted bot's lessons going away.
	if _, err := svc.SaveLesson(ctx, "chef", Lesson{Text: "Mention seasonal ingredients."}); err != nil {
		t.Fatal(err)
	}
	l, _ = svc.LessonsFor(ctx, "chef")
	if err := svc.DeleteLesson(ctx, "chef", l.Lessons[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ForgetLessons(ctx, "chef"); err != nil {
		t.Fatal(err)
	}
	if l, _ := svc.LessonsFor(ctx, "chef"); len(l.Lessons) != 0 {
		t.Fatalf("lessons outlived the bot: %+v", l)
	}
}

func TestOptillmTechnique(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("json.Unmarshal: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, m)
		mu.Unlock()
		if _, err := w.Write([]byte(`{"model":"llama3.2","choices":[{"message":{"content":"Hi."}}]}`)); err != nil {
			t.Errorf("w.Write: %v", err)
		}
	}))
	defer ts.Close()
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveProvider(ctx, Provider{Name: "opt", Kind: llm.KindOptillm, BaseURL: ts.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProvider(ctx, Provider{Name: "plain", Kind: llm.KindOpenAI, BaseURL: ts.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "bad", Backend: "opt", Technique: "spl; rm -rf"}); err == nil {
		t.Fatal("bad technique accepted")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "thinker", Backend: "opt", Model: "llama3.2", Technique: "SPL&memory", TechniqueLearning: true}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "plainbot", Backend: "plain", Technique: "re2"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	for _, name := range []string{"thinker", "plainbot"} {
		c, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: name})
		if _, err := svc.Send(ctx, SendParams{ConversationID: c.ID, User: Participant{ID: "ann"}, Content: "hi"}); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[0]["optillm_approach"] != "spl&memory" || bodies[0]["spl_learning"] != true || bodies[0]["model"] != "llama3.2" {
		t.Fatalf("optillm request: %v", bodies)
	}
	if _, has := bodies[1]["optillm_approach"]; has {
		t.Fatal("technique sent to a plain OpenAI-compatible server")
	}
	_ = context.Background
}
