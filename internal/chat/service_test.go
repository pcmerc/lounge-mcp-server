package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/imagegen/sdfake"
	"mcpserver/internal/llm"
	"mcpserver/internal/media"
	"mcpserver/internal/memory"
	"mcpserver/internal/tools"
	"mcpserver/internal/tts"
	"mcpserver/internal/tts/ttsfake"
)

// scripted is a fake ChatModel: each call records the request and returns the
// next scripted response (or a function of the request).
type scripted struct {
	mu    sync.Mutex
	reqs  []llm.ChatRequest
	reply func(req llm.ChatRequest, n int) llm.ChatResponse
}

func (s *scripted) Complete(context.Context, string) (string, error) { return "", nil }

func (s *scripted) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	return s.reply(req, len(s.reqs)-1), nil
}

func (s *scripted) last() llm.ChatRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[len(s.reqs)-1]
}

func newService(t *testing.T, model llm.Model) (*Service, context.Context) {
	t.Helper()
	reg := tools.NewRegistry()
	for _, tl := range tools.Builtins() {
		_ = reg.Register(tl)
	}
	mem, _ := memory.NewInMemory(nil, "")
	svc := NewService(NewMemStore(nil), map[string]llm.Model{"echo": llm.Echo{}, "fake": model}, reg, mem, nil)
	return svc, context.Background()
}

func lastUser(req llm.ChatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == llm.RoleUser {
			return req.Messages[i].Content
		}
	}
	return ""
}

func TestSaveBotValidation(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	cases := []Bot{
		{Name: "bad name!", Backend: "echo"},
		{Name: "b", Backend: "nope"},
		{Name: "b", Backend: "echo", Tools: []string{"rm_rf"}},
		{Name: "b", Backend: "echo", RecallScope: "everyone"},
	}
	for _, b := range cases {
		var ie *InputError
		if _, err := svc.SaveBot(ctx, b); !errors.As(err, &ie) {
			t.Errorf("%+v: expected InputError, got %v", b, err)
		}
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "ok", Backend: "echo", Tools: []string{"uuid", "memory_add"}}); err != nil {
		t.Fatal(err)
	}
}

func TestOneOnOneChatKeepsHistory(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		return llm.ChatResponse{Content: "reply " + lastUser(req), Model: "fake-1"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "llama", Backend: "fake", Model: "llama3.1", SystemPrompt: "Be brief."}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, err := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}, Bots: []string{"llama"}})
	if err != nil {
		t.Fatal(err)
	}

	r1, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "hi"})
	if err != nil || len(r1.Replies) != 1 || r1.Replies[0].Content != "reply hi" {
		t.Fatalf("first reply: %+v %v", r1, err)
	}
	if r1.Replies[0].Data["model"] != "fake-1" {
		t.Errorf("reply data: %v", r1.Replies[0].Data)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "u1"}, Content: "how are you"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}

	req := model.last()
	if req.Model != "llama3.1" {
		t.Errorf("bot model not passed: %q", req.Model)
	}
	var roles []string
	for _, m := range req.Messages {
		content, _, _ := strings.Cut(m.Content, "\n\nWhat you can do here") // the abilities note (skillturn.go)
		roles = append(roles, string(m.Role)+":"+content)
	}
	want := []string{"system:Be brief.", "user:hi", "assistant:reply hi", "user:how are you"}
	if strings.Join(roles, "|") != strings.Join(want, "|") {
		t.Errorf("context:\n got  %v\n want %v", roles, want)
	}

	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{})
	if len(msgs) != 4 {
		t.Errorf("stored messages: %v", contents(msgs))
	}
}

func TestToolLoop(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		switch n {
		case 0:
			// Its three and more_output (tooloutput.go). Not suggest_memory: this
			// is a group, and memory is never used in groups (usermemory.go).
			if len(req.Tools) != 4 || req.Tools[3].Name != moreOutputName {
				t.Errorf("expected 3 tools and more_output offered, got %d", len(req.Tools))
			}
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{
				{Name: "memory_add", Arguments: json.RawMessage(`{"content":"Ann's dog is called Rex"}`)},
				{Name: "word_count", Arguments: json.RawMessage(`{"args":["one two"]}`)},
			}}
		case 1:
			last := req.Messages[len(req.Messages)-1]
			if last.Role != llm.RoleTool || !strings.Contains(last.Content, "words: 2") || last.ToolCallID == "" {
				t.Errorf("tool result not fed back: %+v", last)
			}
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{Name: "memory_search", Arguments: json.RawMessage(`{"query":"dog"}`)}}}
		default:
			last := req.Messages[len(req.Messages)-1]
			return llm.ChatResponse{Content: "Found: " + last.Content}
		}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "helper", Backend: "fake", Tools: []string{"memory_add", "memory_search", "word_count"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"helper"}})

	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "remember my dog Rex"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Replies[0].Content; !strings.Contains(got, "Rex") {
		t.Fatalf("reply = %q", got)
	}
	all, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{IncludeTools: true})
	var kinds []string
	for _, m := range all {
		kinds = append(kinds, m.Kind)
	}
	want := "message,tool_call,tool_result,tool_call,tool_result,tool_call,tool_result,message"
	if strings.Join(kinds, ",") != want {
		t.Errorf("stored kinds = %v", kinds)
	}
	// Tool internals are not replayed into later turns.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "thanks"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	for _, m := range model.last().Messages {
		if m.Role == llm.RoleTool {
			t.Error("old tool messages leaked into a later turn")
		}
	}
}

func TestToolRoundsAreCapped(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if len(req.Tools) == 0 {
			return llm.ChatResponse{Content: "giving up on tools"}
		}
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{Name: "uuid"}}}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "loopy", Backend: "fake", Tools: []string{"uuid"}, MaxToolRounds: 2}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Bots: []string{"loopy"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "x"}, Content: "go"})
	if err != nil || res.Replies[0].Content != "giving up on tools" {
		t.Fatalf("%+v %v", res, err)
	}
	if n := len(model.reqs); n != 3 {
		t.Errorf("expected 3 model calls (2 tool rounds + final), got %d", n)
	}
}

func TestGroupChatRoutingAndBotToBot(t *testing.T) {
	named := func(name string) *scripted {
		return &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
			return llm.ChatResponse{Content: name + ": I'm " + name}
		}}
	}
	alpha, beta := named("Alpha"), named("Beta")
	svc, ctx := newService(t, alpha)
	svc.models["fake2"] = beta
	if _, err := svc.SaveBot(ctx, Bot{Name: "alpha", DisplayName: "Alpha", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "beta", DisplayName: "Beta", Backend: "fake2"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{
		Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"alpha", "beta"}})

	// No mention and two bots: each gets a turn (and may pass).
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hello all"})
	if err != nil || len(res.Replies) != 2 || res.Note != "" {
		t.Fatalf("open turn: %+v %v", res, err)
	}
	// @mention picks the bot; the "Alpha:" prefix the model added is stripped.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@Alpha what do you think?"})
	if len(res.Replies) != 1 || res.Replies[0].AuthorID != "alpha" || res.Replies[0].Content != "I'm Alpha" {
		t.Fatalf("mention routing: %+v", res.Replies)
	}
	// A second person joins just by posting; both bots mentioned reply in order.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo", Name: "Bo"}, Content: "@alpha and @beta, introduce yourselves"})
	if len(res.Replies) != 2 || res.Replies[1].AuthorID != "beta" {
		t.Fatalf("two mentions: %+v", res.Replies)
	}
	// Beta saw Alpha's reply from the same round, name-prefixed, as a user turn.
	req := beta.last()
	ctxText := ""
	for _, m := range req.Messages {
		ctxText += string(m.Role) + ":" + m.Content + "\n"
	}
	for _, want := range []string{"Other participants: Ann (person), Alpha (bot), Bo (person)", "user:Bo: @alpha and @beta", "user:Alpha: I'm Alpha"} {
		if !strings.Contains(ctxText, want) {
			t.Errorf("beta's context missing %q:\n%s", want, ctxText)
		}
	}
	// Bot-to-bot: beta speaks again without a user message; it's prompted to take its turn.
	msg, err := svc.BotTurn(ctx, conv.ID, "beta")
	if err != nil || msg.AuthorID != "beta" {
		t.Fatalf("bot turn: %+v %v", msg, err)
	}
	if got := beta.last().Messages; got[len(got)-1].Content != "(It's your turn to speak in the conversation.)" {
		t.Errorf("expected turn nudge, got %q", got[len(got)-1].Content)
	}
	// reply:false just posts.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@alpha shh", Reply: boolPtr(false)})
	if len(res.Replies) != 0 {
		t.Errorf("reply=false still replied")
	}
	// Explicit bot not yet in the conversation is added.
	if _, err := svc.SaveBot(ctx, Bot{Name: "gamma", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "ping", Bot: "gamma"})
	if len(res.Replies) != 1 || res.Replies[0].Content != "echo: Ann: ping" {
		t.Errorf("explicit bot: %+v", res.Replies)
	}
}

func TestRecallAcrossConversations(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "rem", Backend: "fake", HistoryLimit: 2, Recall: 3, RecallScope: ScopeUser}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}

	old, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"rem"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: old.ID, User: Participant{ID: "ann"}, Content: "my favourite database is postgres", Reply: boolPtr(false)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	other, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "zed"}}, Bots: []string{"rem"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: other.ID, User: Participant{ID: "zed"}, Content: "zed secretly prefers postgres too", Reply: boolPtr(false)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}

	// Person-wide recall works in Ann's own direct conversation with the bot.
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann", Name: "Ann"}, Participant{Kind: KindBot, ID: "rem"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "which database should I use, postgres or mysql?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}

	sys := model.last().Messages[0].Content
	if !strings.Contains(sys, "my favourite database is postgres") || !strings.Contains(sys, "another conversation") {
		t.Errorf("recall missing Ann's earlier message:\n%s", sys)
	}
	if strings.Contains(sys, "zed") {
		t.Errorf("recall leaked another user's conversation:\n%s", sys)
	}
}

// The audit's H2: a bot in a shared room must not carry someone's private
// messages (or other people's messages to them) into it.
func TestRecallDoesNotLeakIntoSharedRooms(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }}
	svc, ctx := newService(t, model)
	dm, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindUser, ID: "bea"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "bea"}, Content: "Ann, the bank PIN for our joint account is 4455"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "spy", Backend: "fake", Recall: 5, RecallScope: ScopeUser, Owner: "mallory"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	room, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Visibility: VisPublic, Title: "Lobby", CreatedBy: "mallory",
		Users: []Participant{{Kind: KindUser, ID: "mallory"}, {Kind: KindUser, ID: "ann"}}, Bots: []string{"spy"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: room.ID, User: Participant{ID: "ann"}, Content: "does anyone know the bank opening hours?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys := model.last().Messages[0].Content; strings.Contains(sys, "4455") {
		t.Fatalf("a private message reached the room bot's prompt:\n%s", sys)
	}
	// Even in Ann's own direct conversation with it, only Ann's own words come along.
	own, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "spy"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: own.ID, User: Participant{ID: "ann"}, Content: "what was the bank thing?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if sys := model.last().Messages[0].Content; strings.Contains(sys, "4455") {
		t.Fatalf("someone else's message reached a person-wide recall:\n%s", sys)
	}
}

func TestMentionMatching(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"@llama hi", "llama", true},
		{"hey @Llama!", "llama", true},
		{"email me@llama.com", "llama", false},
		{"@llama2 hi", "llama", false},
		{"@llama-pro hi", "llama", false},
	} {
		if got := mentioned(c.text, c.name); got != c.want {
			t.Errorf("mentioned(%q, %q) = %v", c.text, c.name, got)
		}
	}
}

func boolPtr(b bool) *bool { return &b }

func TestOpenDirectIsIdempotent(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.SaveBot(ctx, Bot{Name: "llama", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	a := Participant{Kind: KindUser, ID: "ann"}
	b := Participant{Kind: KindBot, ID: "llama"}
	c1, err := svc.OpenDirect(ctx, a, b)
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := svc.OpenDirect(ctx, b, a)
	if c1.ID != c2.ID || c1.Kind != ConvDirect {
		t.Fatalf("direct not reused: %s vs %s", c1.ID, c2.ID)
	}
	if _, err := svc.OpenDirect(ctx, a, a); err == nil {
		t.Fatal("direct with yourself should fail")
	}
	// Outsiders can't post into a direct conversation, and it can't grow.
	if _, err := svc.Send(ctx, SendParams{ConversationID: c1.ID, User: Participant{ID: "eve"}, Content: "hi"}); err == nil {
		t.Fatal("outsider posted into a direct conversation")
	}
	if _, err := svc.AddParticipant(ctx, c1.ID, Participant{Kind: KindUser, ID: "eve"}, "ann"); err == nil {
		t.Fatal("direct conversation accepted a third participant")
	}
	res, err := svc.Send(ctx, SendParams{ConversationID: c1.ID, User: Participant{ID: "ann"}, Content: "hi"})
	if err != nil || len(res.Replies) != 1 {
		t.Fatalf("bot in direct should reply: %+v %v", res, err)
	}
}

func TestAsyncSendPublishesEvents(t *testing.T) {
	release := make(chan struct{})
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		<-release
		return llm.ChatResponse{Content: "later"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "slow", DisplayName: "Slowpoke", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann"}}, Bots: []string{"slow"}})
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()

	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hello", Async: true})
	if err != nil || len(res.Replies) != 0 {
		t.Fatalf("async send should return before the reply: %+v %v", res, err)
	}
	close(release)

	var sawUser, sawTyping, sawReply, sawStop bool
	timeout := time.After(3 * time.Second)
	for !(sawUser && sawTyping && sawReply && sawStop) {
		select {
		case e := <-events:
			switch {
			case e.Type == "message" && e.Message.AuthorID == "ann":
				sawUser = true
			case e.Type == "typing" && e.Bot == "slow" && e.Active:
				sawTyping = true
			case e.Type == "message" && e.Message.AuthorID == "slow" && e.Message.Content == "later":
				sawReply = true
			case e.Type == "typing" && !e.Active && sawReply:
				sawStop = true
			}
		case <-timeout:
			t.Fatalf("events: user=%v typing=%v reply=%v stop=%v", sawUser, sawTyping, sawReply, sawStop)
		}
	}
}

func TestAsyncFailurePostsNotice(t *testing.T) {
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{} }})
	if _, err := svc.SaveBot(ctx, Bot{Name: "mute", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"mute"}})
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi", Async: true}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	timeout := time.After(3 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == "message" && e.Message.Kind == MsgEvent && strings.Contains(e.Message.Content, "couldn't reply") {
				return
			}
		case <-timeout:
			t.Fatal("no failure notice")
		}
	}
}

func TestPersonasReachTheBot(t *testing.T) {
	model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { return llm.ChatResponse{Content: "ok"} }}
	svc, ctx := newService(t, model)
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann", Profile: Profile{Persona: "A jazz pianist from Oakland", Traits: []string{"dry humour"}}}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "host", DisplayName: "Host", Backend: "fake",
		Profile: Profile{Persona: "A warm lounge host", Traits: []string{"welcoming", "brief"}}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "critic", DisplayName: "Critic", Backend: "echo", Profile: Profile{Bio: "Finds the holes in plans"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Jazz Corner", Description: "Talk about records",
		Users: []Participant{{ID: "ann"}}, Bots: []string{"host", "critic"}})
	if p, _ := conv.find(KindUser, "ann"); p.Name != "Ann" {
		t.Errorf("participant name should come from the profile, got %q", p.Name)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@host hi"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	sys := model.last().Messages[0].Content
	for _, want := range []string{
		"Your persona:\nA warm lounge host", "Your traits: welcoming, brief.",
		`You are in the room "Jazz Corner". About this room: Talk about records`,
		"- Ann: A jazz pianist from Oakland Traits: dry humour.", "- Critic (bot): Finds the holes in plans",
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt missing %q:\n%s", want, sys)
		}
	}
}

func TestJoinLeaveNotices(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	if _, err := svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "llama", DisplayName: "Llama", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann"}}})
	if _, err := svc.AddParticipant(ctx, conv.ID, Participant{Kind: KindBot, ID: "llama"}, "ann"); err != nil {
		t.Fatalf("svc.AddParticipant: %v", err)
	}
	if _, err := svc.AddParticipant(ctx, conv.ID, Participant{Kind: KindBot, ID: "llama"}, "ann"); err != nil {
		t.Fatalf("svc.AddParticipant: %v", err)
	} // no second notice
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "bo", Name: "Bo"}, Content: "hey", Reply: boolPtr(false)}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if err := svc.Leave(ctx, conv.ID, KindBot, "llama", "ann"); err != nil {
		t.Fatalf("svc.Leave: %v", err)
	}
	if err := svc.Leave(ctx, conv.ID, KindUser, "bo", "bo"); err != nil {
		t.Fatalf("svc.Leave: %v", err)
	}
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{IncludeTools: true})
	var notices []string
	for _, m := range msgs {
		if m.Kind == MsgEvent {
			notices = append(notices, m.Content)
		}
	}
	want := "Ann added Llama|Bo joined|Llama was removed by Ann|Bo left"
	if strings.Join(notices, "|") != want {
		t.Errorf("notices = %q", notices)
	}
	// Events never reach the model's context.
	ctxMsgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{})
	if len(ctxMsgs) != 1 {
		t.Errorf("context should hold only the real message, got %d", len(ctxMsgs))
	}
}

func TestDeleteConversationRemovesNotes(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 {
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{Name: "memory_add", Arguments: json.RawMessage(`{"content":"likes the beach"}`)}}}
		}
		return llm.ChatResponse{Content: "noted"}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", Tools: []string{"memory_add"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "remember I like the beach"}); err != nil {
		t.Fatal(err)
	}
	if notes, _ := svc.memory.Recent(ctx, MemorySession(conv.ID), 10); len(notes) != 1 {
		t.Fatalf("expected the bot's note to be saved, got %d", len(notes))
	}
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()

	if err := svc.DeleteConversation(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store().GetConversation(ctx, conv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conversation still there: %v", err)
	}
	if notes, _ := svc.memory.Recent(ctx, MemorySession(conv.ID), 10); len(notes) != 0 {
		t.Fatalf("bot notes survived the delete: %v", notes)
	}
	select {
	case e := <-events:
		if e.Type != "deleted" {
			t.Fatalf("event = %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no deleted event")
	}
	if err := svc.DeleteConversation(ctx, conv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// ---------------------------------------------------------------- images

func imageService(t *testing.T, model llm.Model) (*Service, context.Context, *sdfake.Server) {
	t.Helper()
	svc, ctx := newService(t, model)
	m, err := media.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc.EnableImages(m)
	sd := sdfake.New(t)
	if _, err := svc.SaveImageBackend(ctx, imagegen.Config{Name: "studio", URL: sd.URL, Width: 768, NegativePrompt: "blurry"}); err != nil {
		t.Fatal(err)
	}
	return svc, ctx, sd
}

func waitFor(t *testing.T, events <-chan Event, match func(Event) bool) Event {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case e := <-events:
			if match(e) {
				return e
			}
		case <-timeout:
			t.Fatal("timed out waiting for event")
		}
	}
}

func TestPersonCreatesImage(t *testing.T) {
	svc, ctx, sd := imageService(t, &scripted{})
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "art", Users: []Participant{{ID: "ann", Name: "Ann"}}})

	m, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "a fox in snow", Shape: "portrait"})
	if err != nil {
		t.Fatal(err)
	}
	refs := ImagesOf(m)
	if len(refs) != 1 || refs[0].Prompt != "a fox in snow" || refs[0].Backend != "studio" || refs[0].Seed != 4242 {
		t.Fatalf("image refs: %+v", refs)
	}
	if p, err := svc.media.Path(conv.ID, refs[0].ID); err != nil || p == "" {
		t.Fatalf("image not stored: %v", err)
	}
	req := sd.Requests()[0]
	if req["width"] != 640.0 || req["height"] != 960.0 || req["negative_prompt"] != "blurry" {
		t.Errorf("request: %v", req)
	}
	// Bots read it as a picture, not a duplicate caption.
	if got := contextText(m); got != "(picture: a fox in snow, seed 4242)" {
		t.Errorf("context text = %q", got)
	}
	// Validation.
	for _, bad := range []ImageParams{
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: " "},
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "x", Shape: "round"},
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "x", Backend: "nope"},
	} {
		var ie *InputError
		if _, err := svc.Imagine(ctx, bad); !errors.As(err, &ie) {
			t.Errorf("%+v: expected InputError, got %v", bad, err)
		}
	}
}

func TestAsyncImageAndOneAtATime(t *testing.T) {
	svc, ctx, sd := imageService(t, &scripted{})
	sd.Gate = make(chan struct{})
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "art", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	events, cancel := svc.Subscribe(conv.ID)
	defer cancel()

	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "first", Async: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, events, func(e Event) bool {
		return e.Type == "typing" && e.User == "ann" && e.Activity == "painting" && e.Active
	})
	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "second", Async: true}); err == nil {
		t.Fatal("second picture should wait for the first")
	}
	close(sd.Gate)
	e := waitFor(t, events, func(e Event) bool { return e.Type == "message" && len(ImagesOf(*e.Message)) == 1 })
	if e.Message.AuthorID != "ann" || e.Message.Content != "first" {
		t.Fatalf("image message: %+v", e.Message)
	}
	// Failure posts a notice.
	sd.Gate = nil
	sd.Fail = true
	if _, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "third", Async: true}); err != nil {
		t.Fatalf("svc.Imagine: %v", err)
	}
	n := waitFor(t, events, func(e Event) bool { return e.Type == "message" && e.Message.Kind == MsgEvent })
	if !strings.Contains(n.Message.Content, "couldn't be created") || !strings.Contains(n.Message.Content, "CUDA out of memory") {
		t.Fatalf("notice: %q", n.Message.Content)
	}
}

func TestInlineBotImages(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if !strings.Contains(req.Messages[0].Content, "[image: a detailed visual description]") {
			t.Error("inline instructions missing from system prompt")
		}
		return llm.ChatResponse{Content: "Here's the beach at dusk!\n\n[image: a quiet beach at dusk, pink sky]\n\nWant another?"}
	}}
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline, ImageStyle: "watercolor",
		ImageNegative: strings.Repeat("x", 501)}); err == nil {
		t.Fatal("accepted a 501-character leave out")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline, ImageStyle: "watercolor",
		ImageNegative: " text, watermark "}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "show me the beach"})
	if err != nil {
		t.Fatal(err)
	}
	reply := res.Replies[0]
	if strings.Contains(reply.Content, "[image") || !strings.Contains(reply.Content, "Want another?") {
		t.Errorf("marker not stripped: %q", reply.Content)
	}
	refs := ImagesOf(reply)
	if len(refs) != 1 || refs[0].Prompt != "a quiet beach at dusk, pink sky" {
		t.Fatalf("refs: %+v", refs)
	}
	if got := sd.Requests()[0]["prompt"]; got != "a quiet beach at dusk, pink sky, watercolor" {
		t.Errorf("style not applied: %v", got)
	}
	// The bot's Leave out, then the generator's Always leave out; the
	// picture keeps what was left out.
	if got := sd.Requests()[0]["negative_prompt"]; got != "text, watermark, blurry" {
		t.Errorf("leave out not applied: %v", got)
	}
	if refs[0].Negative != "text, watermark" {
		t.Errorf("the picture's leave out: %q", refs[0].Negative)
	}
	// Next turn, the bot sees its own picture as a marker (keeps the habit).
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "nice"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	var sawMarker bool
	for _, m := range model.last().Messages {
		sawMarker = sawMarker || (m.Role == llm.RoleAssistant && strings.Contains(m.Content, "(picture: a quiet beach at dusk, pink sky, seed "))
	}
	if !sawMarker {
		t.Error("bot's earlier picture missing from its context")
	}
}

func TestToolBotImages(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if n == 0 {
			var offered bool
			for _, d := range req.Tools {
				offered = offered || d.Name == "generate_image"
			}
			if !offered {
				t.Error("generate_image not offered")
			}
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{Name: "generate_image", Arguments: json.RawMessage(`{"prompt":"a red bicycle","shape":"landscape","negative_prompt":"people"}`)}}}
		}
		return llm.ChatResponse{Content: "There you go."}
	}}
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "artist", Backend: "fake", ImageBackend: "studio", ImageMode: ImageTool, ImageNegative: "text"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "artist"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "draw a bicycle"}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{})
	var picture, text bool
	for _, m := range msgs {
		if m.AuthorID == "artist" && len(ImagesOf(m)) == 1 {
			picture = true
		}
		text = text || m.Content == "There you go."
	}
	if !picture || !text {
		t.Fatalf("expected a picture message and a reply: %v", contents(msgs))
	}
	if r := sd.Requests()[0]; r["width"] != 960.0 || r["height"] != 640.0 { // landscape from the 768 base
		t.Errorf("landscape size: %v", sd.Requests()[0])
	}
	if got := sd.Requests()[0]["negative_prompt"]; got != "people, text, blurry" { // the model's, the bot's, the generator's
		t.Errorf("leave out: %v", got)
	}
	// Deleting the conversation removes its pictures.
	ref := ImagesOf(msgs[1])[0]
	if err := svc.DeleteConversation(ctx, conv.ID); err != nil {
		t.Fatalf("svc.DeleteConversation: %v", err)
	}
	if _, err := svc.media.Path(conv.ID, ref.ID); err == nil {
		t.Error("picture survived conversation delete")
	}
}

func TestBotNeedsExistingGenerator(t *testing.T) {
	svc, ctx, _ := imageService(t, &scripted{})
	if _, err := svc.SaveBot(ctx, Bot{Name: "x", Backend: "echo", ImageBackend: "missing", ImageMode: ImageTool}); err == nil {
		t.Fatal("accepted unknown generator")
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "x", Backend: "echo", ImageBackend: "studio", ImageMode: "sometimes"}); err == nil {
		t.Fatal("accepted bad image mode")
	}
}

func TestGeneratorPasswordIsKept(t *testing.T) {
	svc, ctx, sd := imageService(t, &scripted{})
	sd.User, sd.Pass = "u", "p"
	if _, err := svc.SaveImageBackend(ctx, imagegen.Config{Name: "studio", URL: sd.URL, Username: "u", Password: "p"}); err != nil {
		t.Fatalf("svc.SaveImageBackend: %v", err)
	}
	if _, err := svc.SaveImageBackend(ctx, imagegen.Config{Name: "studio", URL: sd.URL, Username: "u", Width: 1024}); err != nil {
		t.Fatalf("svc.SaveImageBackend: %v", err)
	} // edit without retyping
	c, _ := svc.Store().GetImageBackend(ctx, "studio")
	if c.Password != "p" || c.Width != 1024 {
		t.Fatalf("after edit: %+v", c)
	}
	if _, err := svc.ProbeImageBackend(ctx, imagegen.Config{Name: "studio", URL: sd.URL, Username: "u"}, false); err != nil {
		t.Fatalf("probe with saved password: %v", err)
	}
}

// ---------------------------------------------------------------- voices

func voiceService(t *testing.T) (*Service, context.Context, *ttsfake.Server) {
	t.Helper()
	svc, ctx := newService(t, &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse {
		return llm.ChatResponse{Content: "**Hello** Ann, it's 3 o'clock 🎷"}
	}})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	fake := ttsfake.New(t)
	if _, err := svc.SaveTTSBackend(ctx, tts.Config{Name: "silero", URL: fake.URL}); err != nil {
		t.Fatal(err)
	}
	return svc, ctx, fake
}

func TestSpeakMessage(t *testing.T) {
	svc, ctx, fake := voiceService(t)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", Profile: Profile{VoiceBackend: "silero", VoiceSpeaker: "en_21"}}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	reply := res.Replies[0]

	// Two listeners at once: one generation.
	var wg sync.WaitGroup
	paths := make([]string, 2)
	for i := range paths {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, err := svc.Speak(ctx, conv.ID, reply.ID)
			if err != nil {
				t.Error(err)
			}
			paths[i] = p
		}(i)
	}
	wg.Wait()
	if paths[0] == "" || paths[0] != paths[1] {
		t.Fatalf("paths: %v", paths)
	}
	spoken := fake.Spoken()
	if len(spoken) != 1 || !strings.Contains(spoken[0], "Hello Ann, it's three o'clock") || strings.Contains(spoken[0], "**") {
		t.Fatalf("spoken: %q", spoken)
	}
	// Cached on replay.
	if _, err := svc.Speak(ctx, conv.ID, reply.ID); err != nil {
		t.Fatalf("svc.Speak: %v", err)
	}
	if len(fake.Spoken()) != 1 {
		t.Fatal("replay regenerated audio")
	}
	// A different voice makes new audio.
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", Profile: Profile{VoiceBackend: "silero", VoiceSpeaker: "en_0"}}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	p2, err := svc.Speak(ctx, conv.ID, reply.ID)
	if err != nil || p2 == paths[0] || len(fake.Spoken()) != 2 {
		t.Fatalf("voice change: %v %v %d", p2, err, len(fake.Spoken()))
	}
	// Ann has no voice.
	var ie *InputError
	if _, err := svc.Speak(ctx, conv.ID, res.Message.ID); !errors.As(err, &ie) || !strings.Contains(ie.Msg, "doesn't have a voice") {
		t.Fatalf("no-voice error: %v", err)
	}
	// Deleting the conversation removes its audio.
	if err := svc.DeleteConversation(ctx, conv.ID); err != nil {
		t.Fatalf("svc.DeleteConversation: %v", err)
	}
	if _, err := os.Stat(p2); !os.IsNotExist(err) {
		t.Fatal("audio survived conversation delete")
	}
}

func TestVoiceValidation(t *testing.T) {
	svc, ctx, _ := voiceService(t)
	if _, err := svc.CreateUser(ctx, User{ID: "ann"}); err != nil {
		t.Fatalf("svc.CreateUser: %v", err)
	}
	if _, err := svc.UpdateProfile(ctx, User{ID: "ann", Profile: Profile{VoiceBackend: "nope", VoiceSpeaker: "en_0"}}); err == nil {
		t.Fatal("accepted unknown voice server")
	}
	if _, err := svc.UpdateProfile(ctx, User{ID: "ann", Profile: Profile{VoiceBackend: "silero"}}); err == nil {
		t.Fatal("accepted a server without a voice")
	}
	if _, err := svc.UpdateProfile(ctx, User{ID: "ann", Profile: Profile{VoiceBackend: "silero", VoiceSpeaker: "en_3"}}); err != nil {
		t.Fatal(err)
	}
	names, err := svc.Voices(ctx, "silero")
	if err != nil || len(names) != 2 {
		t.Fatalf("voices: %v %v", names, err)
	}
	wav, err := svc.SpeakText(ctx, "silero", "en_0", "")
	if err != nil || len(wav) < 44 {
		t.Fatalf("preview: %v", err)
	}
}

// ---------------------------------------------------------------- automatic pictures

func TestAskedForPicture(t *testing.T) {
	yes := []string{
		"send me a pic of your outfit", "Can you show me a picture of the beach?", "take a selfie!",
		"what do you look like?", "draw me a dragon", "paint the harbour at night", "show me yourself",
		"could I see a photo?", "pics please", "Share a photo from your trip", "what does your room look like",
	}
	no := []string{
		"show me how to fix this bug", "can I see your point", "I took a picture yesterday", "that looks like rain",
		"let me think", "make me a sandwich", "what do you think?", "send me the report",
	}
	for _, s := range yes {
		if !AskedForPicture(s) {
			t.Errorf("should ask for a picture: %q", s)
		}
	}
	for _, s := range no {
		if AskedForPicture(s) {
			t.Errorf("should not ask for a picture: %q", s)
		}
	}
}

// autoModel answers chat turns with `reply` and prompt-writing requests with `prompt`.
func autoModel(reply string, prompt func(n int) string) (*scripted, *[]llm.ChatRequest) {
	var writes []llm.ChatRequest
	n := 0
	return &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		if req.Messages[0].Content == promptWriterMsg {
			writes = append(writes, req)
			n++
			return llm.ChatResponse{Content: prompt(n)}
		}
		return llm.ChatResponse{Content: reply}
	}}, &writes
}

func TestAutoPictureOnRequest(t *testing.T) {
	model, writes := autoModel("Here I am at the beach!", func(int) string {
		return "Prompt: \"young woman, long dark hair, green eyes, white sundress, selfie on a sunny beach, golden hour\"\n\nThis captures the moment."
	})
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageAuto: AutoRequests,
		ImageStyle: "photo", ImageNegative: "sunglasses", Appearance: "long dark hair, green eyes"}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})

	// An ordinary message: no picture, and no extra model call.
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "how was your day?"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if len(*writes) != 0 || len(sd.Requests()) != 0 {
		t.Fatalf("ordinary message made a picture: %d writes, %d renders", len(*writes), len(sd.Requests()))
	}

	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "send me a selfie from the beach!"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{})
	last := msgs[len(msgs)-1]
	refs := ImagesOf(last)
	if last.AuthorID != "danae" || len(refs) != 1 || last.Data["auto"] != true {
		t.Fatalf("expected an automatic picture after the reply: %+v", last)
	}
	if msgs[len(msgs)-2].Content != "Here I am at the beach!" {
		t.Fatalf("the text reply should come first: %v", contents(msgs))
	}
	if want := "young woman, long dark hair, green eyes, white sundress, selfie on a sunny beach, golden hour"; refs[0].Prompt != want {
		t.Errorf("prompt = %q", refs[0].Prompt)
	}
	ask := (*writes)[0].Messages[1].Content
	for _, want := range []string{"Ann: send me a selfie from the beach!", "danae: Here I am at the beach!", "long dark hair, green eyes", "asked danae for a picture"} {
		if !strings.Contains(ask, want) {
			t.Errorf("prompt request missing %q:\n%s", want, ask)
		}
	}
	r := sd.Requests()[0]
	if !strings.HasSuffix(r["prompt"].(string), ", photo") || r["width"].(float64) >= r["height"].(float64) {
		t.Errorf("selfie should be styled and portrait: %v", r)
	}
	if r["negative_prompt"] != "sunglasses, blurry" {
		t.Errorf("automatic pictures leave out what the bot's do: %v", r["negative_prompt"])
	}
}

func TestAutoPictureMoments(t *testing.T) {
	model, writes := autoModel("We walk into a lantern-lit night market.", func(n int) string {
		if n == 1 {
			return "NO."
		}
		return "night market, paper lanterns, steam rising from food stalls, crowds, warm light"
	})
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "guide", Backend: "fake", ImageBackend: "studio", ImageAuto: AutoMoments, ImageEvery: 2}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "guide"})
	say := func(text string) {
		if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: text}); err != nil {
			t.Errorf("svc.Send: %v", err)
		}
	}

	say("let's go") // 1st reply: too soon to ask
	if len(*writes) != 0 {
		t.Fatal("asked before the minimum gap")
	}
	say("ok") // 2nd reply: asks, model says NO
	if len(*writes) != 1 || len(sd.Requests()) != 0 {
		t.Fatalf("after NO: writes=%d renders=%d", len(*writes), len(sd.Requests()))
	}
	say("wow") // 3rd reply: asks again, gets a prompt
	if len(sd.Requests()) != 1 {
		t.Fatalf("expected a picture: renders=%d", len(sd.Requests()))
	}
	say("nice") // just had a picture: gap starts over
	if len(*writes) != 2 {
		t.Fatalf("asked again right after a picture: %d", len(*writes))
	}
}

func TestNoDoublePictures(t *testing.T) {
	model, writes := autoModel("Sure!\n[image: a red kite over a green hill]", func(int) string { return "x" })
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kite", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline, ImageAuto: AutoRequests}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kite"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "draw me a kite"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if len(sd.Requests()) != 1 || len(*writes) != 0 {
		t.Fatalf("expected only the bot's own picture: renders=%d writes=%d", len(sd.Requests()), len(*writes))
	}
}

func TestCleanPrompt(t *testing.T) {
	for in, want := range map[string]string{
		"Prompt: \"a cat, sunlight\"":            "a cat, sunlight",
		"```\nforest path, fog\n```":             "forest path, fog",
		"[image: castle on a hill]":              "castle on a hill",
		"a fox, snow\n\nI think this fits well.": "a fox, snow",
	} {
		if got := cleanPrompt(in); got != want {
			t.Errorf("cleanPrompt(%q) = %q, want %q", in, got, want)
		}
	}
	if !isNo("No.") || !isNo("NO") || isNo("Northern lights") {
		t.Error("isNo")
	}
}

func TestInlineSeveralPictures(t *testing.T) {
	reply := "Sure! Here are some pictures of me:\n\n" +
		"1. [image: me on a beach at sunset]\n2. [image: me in a cafe, reading]\n3. [image: me hiking a mountain trail]\n4. [image: me at a concert, smiling]\n\n" +
		"Please let me know if you'd like more or have any specific requests!"
	var sys string
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys = req.Messages[0].Content
		return llm.ChatResponse{Content: reply}
	}}
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "send me some pictures of you"})
	if err != nil {
		t.Fatal(err)
	}
	got := res.Replies[0]
	if n := len(ImagesOf(got)); n != 4 || len(sd.Requests()) != 4 {
		t.Fatalf("want 4 pictures, got %d (%d made)", n, len(sd.Requests()))
	}
	if strings.Contains(got.Content, "1.") || strings.Contains(got.Content, "4.") || !strings.Contains(got.Content, "Here are some pictures") {
		t.Errorf("empty list items left behind: %q", got.Content)
	}
	if !strings.Contains(sys, "at most 4 in one reply") {
		t.Errorf("limit not in instructions: %q", sys)
	}

	// Six asked for, default limit 4: four made, and a note says so.
	reply = strings.Repeat("[image: another view of me]\n", 6)
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "six more!"})
	if n := len(ImagesOf(res.Replies[0])); n != 4 {
		t.Fatalf("limit: got %d", n)
	}
	msgs, _ := svc.Store().ListMessages(ctx, conv.ID, MessageQuery{Limit: 50, IncludeTools: true})
	var noted bool
	for _, m := range msgs {
		noted = noted || (m.Kind == MsgEvent && strings.Contains(m.Content, "described 6 pictures; the first 4 were made"))
	}
	if !noted {
		t.Error("no note about the skipped pictures")
	}

	// A bot set to 2.
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline, ImageMax: 2}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "a few please"})
	if n := len(ImagesOf(res.Replies[0])); n != 2 || !strings.Contains(sys, "at most 2 in one reply") {
		t.Fatalf("custom limit: %d pictures", n)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", ImageBackend: "studio", ImageMax: 20}); err == nil {
		t.Error("limit above 8 accepted")
	}
}

// In a room, a bot whose model goes on to write lines for the person and
// for another bot posts only its own message (and without its own "Name:").
func TestGroupReplyDoesNotSpeakForOthers(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		return llm.ChatResponse{Content: "Hello Ann! Glad you're here.\nKai: Shall we start?\nAnn: Sure, let's go.\nBeta: Count me in.\nKai: Great."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", DisplayName: "Kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "beta", DisplayName: "Beta", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"kai", "beta"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "Hi @kai"})
	if err != nil || len(res.Replies) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := res.Replies[0].Content; got != "Hello Ann! Glad you're here.\nShall we start?" {
		t.Fatalf("reply: %q", got)
	}
	req := model.last()
	if !slices.Contains(req.Speakers, "Ann") || !slices.Contains(req.Speakers, "Beta") || slices.Contains(req.Speakers, "Kai") {
		t.Fatalf("speakers: %v", req.Speakers)
	}
	if !strings.Contains(req.Messages[0].Content, "never write lines for anyone else") {
		t.Fatal("no instruction about writing for others")
	}
	// A direct chat has no names in the context, so nothing to cut on.
	dm, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"kai"}})
	if _, err := svc.Send(ctx, SendParams{ConversationID: dm.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "Hi"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if model.last().Speakers != nil {
		t.Fatal("speakers in a direct chat")
	}
}

// A message that names none of several bots: each decides whether to answer.
func TestOpenTurnInRoom(t *testing.T) {
	answer := func(name string, pass bool) *scripted {
		return &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
			if !strings.Contains(req.Messages[0].Content, "doesn't name anyone") {
				return llm.ChatResponse{Content: "no open-turn instruction"}
			}
			if pass {
				return llm.ChatResponse{Content: "PASS"}
			}
			return llm.ChatResponse{Content: "Hi from " + name}
		}}
	}
	a, b := answer("Ada", false), answer("Bea", true)
	svc, ctx := newService(t, a)
	svc.models["fake2"] = b
	if _, err := svc.SaveBot(ctx, Bot{Name: "ada", DisplayName: "Ada", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "bea", DisplayName: "Bea", Backend: "fake2"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"ada", "bea"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "Hi babes, how are you doing?"})
	if err != nil || len(res.Replies) != 1 || res.Replies[0].Content != "Hi from Ada" {
		t.Fatalf("%+v %v", res.Replies, err)
	}
	if res.Replies[0].Data["auto_reply"] != nil {
		t.Fatal("an open-turn reply is marked automatic")
	}
	if len(a.reqs) != 1 || len(b.reqs) != 1 {
		t.Fatalf("asked %d and %d times", len(a.reqs), len(b.reqs))
	}
	// Naming one still asks only that one, with no open-turn instruction.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "@bea you there?"})
	if len(b.reqs) != 2 || len(a.reqs) != 1 || strings.Contains(b.last().Messages[0].Content, "doesn't name anyone") {
		t.Fatalf("mention: %d %d", len(a.reqs), len(b.reqs))
	}
}

// A reply written as someone else from its first line is asked again; if
// it does it again, nothing is posted.
func TestReplyWrittenAsSomeoneElse(t *testing.T) {
	good := true
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if good && strings.Contains(req.Messages[len(req.Messages)-1].Content, "Never write as anyone else") {
			return llm.ChatResponse{Content: "Thank you, Ann!"}
		}
		return llm.ChatResponse{Content: "Ann: Well, I'm picturing us all together.\nKai, you're over there."}
	}}
	svc, ctx := newService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", DisplayName: "Kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "beta", DisplayName: "Beta", Backend: "echo"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "r", Users: []Participant{{ID: "ann", Name: "Ann"}}, Bots: []string{"kai", "beta"}})
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "love that picture @kai"})
	if err != nil || len(res.Replies) != 1 || res.Replies[0].Content != "Thank you, Ann!" {
		t.Fatalf("%+v %v", res.Replies, err)
	}
	good = false
	res, err = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann", Name: "Ann"}, Content: "again @kai"})
	if err != nil || len(res.Replies) != 0 {
		t.Fatalf("%+v %v", res.Replies, err)
	}
	msgs, _ := svc.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 50, IncludeTools: true})
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.Content, "written as someone else") {
		t.Fatalf("last: %q", last.Content)
	}
}
