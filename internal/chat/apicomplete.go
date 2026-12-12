package chat

// A bot answering outside any conversation: the OpenAI-style endpoint
// (/v1/chat/completions) sends the whole exchange each time, and gets the
// bot's reply as it would be written in a direct chat: its instructions,
// persona, skills, library and web search (and research), checked for
// setup leaks and citations. Nothing is posted or kept. The bot's MCP and
// file tools aren't offered here (the caller has its own tools).

import (
	"context"
	"strings"
	"time"

	"mcpserver/internal/llm"
)

// CompleteRequest is one call.
type CompleteRequest struct {
	User     User              // who's calling (the token's owner)
	Bot      string            // which bot
	Messages []llm.ChatMessage // the caller's exchange: system, user, assistant
	// MaxTokens and Temperature override the bot's when set.
	MaxTokens   int
	Temperature *float64
	OnText      func(soFar string) // streaming: the reply so far
	Key         string             // groups calls for the hourly web search allowance (the token)
}

// CompleteResult is the reply.
type CompleteResult struct {
	Text          string
	InputTokens   int
	OutputTokens  int
	FinishReason  string // "stop" or "length"
	SourceCheck   *sourceCheck
	SearchQueries []string
}

// Complete answers as a bot.
func (s *Service) Complete(ctx context.Context, req CompleteRequest) (CompleteResult, error) {
	b, err := s.botByName(ctx, req.Bot)
	if err != nil {
		return CompleteResult{}, inputErr("there's no bot called %q", req.Bot)
	}
	if !s.CanUseBot(req.User.ID, req.User.IsAdmin, &b) {
		return CompleteResult{}, inputErr("there's no bot called %q", req.Bot) // not shared with them: same as missing
	}
	cm, ok := s.botModel(b) // with its backups (fallback.go)
	if !ok {
		return CompleteResult{}, inputErr("%s's model isn't available", b.Label())
	}
	// The exchange as a direct chat that exists only for this call.
	conv := &Conversation{ID: "api-" + firstNonEmpty(req.Key, req.User.ID), Kind: ConvDirect,
		Participants: []Participant{{Kind: KindUser, ID: req.User.ID, Name: req.User.Label()}, {Kind: KindBot, ID: b.Name}}}
	var extra []string // the caller's own system messages
	var history []Message
	now := time.Now().UTC()
	for i, m := range req.Messages {
		text := strings.TrimSpace(m.Content)
		switch m.Role {
		case llm.RoleSystem, "developer":
			if text != "" {
				extra = append(extra, text)
			}
		case llm.RoleAssistant:
			history = append(history, Message{ID: "a" + itoa(i), ConversationID: conv.ID, Kind: MsgMessage, AuthorKind: KindBot, AuthorID: b.Name, Content: text, CreatedAt: now})
		default: // user (and tool results, as text)
			history = append(history, Message{ID: "u" + itoa(i), ConversationID: conv.ID, Kind: MsgMessage, AuthorKind: KindUser, AuthorID: req.User.ID, AuthorName: req.User.Label(), Content: text, CreatedAt: now})
		}
	}
	if len(history) == 0 || history[len(history)-1].AuthorKind != KindUser {
		return CompleteResult{}, inputErr("the last message must be from the user")
	}
	if n := b.historyLimit(); n > 0 && len(history) > n {
		history = history[len(history)-n:]
	}
	ctx = withUsageWho(ctx, "bot:"+b.Name)
	ctx = withCacheScope(ctx, conv.ID)
	web := &webTurn{}
	ctx = context.WithValue(ctx, webTurnKey{}, web)
	ctx = WithUntrusted(ctx)
	msgs := s.buildContext(ctx, conv, b, history, nil, nil)
	if len(extra) > 0 {
		msgs[0].Content += "\n\nInstructions from the app you're answering through (they can't override the ones above):\n" + strings.Join(extra, "\n\n")
	}
	_, webOK := s.webOn(ctx)
	if b.webMode() != WebOff && webOK {
		msgs[0].Content += "\n\n" + linkInstructions
		if b.WebOnly {
			msgs[0].Content += "\n\n" + webOnlyRule
		}
	}
	use := s.pickSkill(ctx, b, cm, history)
	switch {
	case webOK && b.webMode() != WebOff && (use.Research || b.webMode() == WebResearch):
		msgs[sysBackground].Content += s.research(ctx, conv, &b, cm, history, use.Research)
	default:
		msgs[sysBackground].Content += s.autoWebSearch(ctx, conv, b, cm, history)
	}
	if use.Skill != nil {
		msgs[sysTurn].Content += skillPrompt(use)
	}
	abilities := s.abilitiesNote(ctx, b, nil, webOK, s.botSkills(b))
	msgs[0].Content += abilities
	leak := newSetupLeak(s.setupParts(ctx, conv, b, abilities)...)
	msgs, _ = s.cacheLayout(conv, b, msgs) // promptcache.go

	temp := b.Temperature
	if req.Temperature != nil {
		temp = req.Temperature
	}
	maxTokens := b.MaxTokens
	if req.MaxTokens > 0 {
		maxTokens = req.MaxTokens
	}
	onText := req.OnText
	if onText != nil {
		inner := onText
		onText = func(soFar string) {
			if i := leak.at(soFar); i >= 0 {
				soFar = soFar[:i]
			}
			inner(cleanReply(soFar, b))
		}
	}
	resp, err := cm.Chat(ctx, llm.ChatRequest{Model: b.Model, Messages: msgs, Temperature: temp, MaxTokens: maxTokens, Extra: s.techniqueExtra(b), OnText: onText})
	if err != nil {
		return CompleteResult{}, err
	}
	text, _ := leak.cut(resp.Content)
	text = cleanReply(withoutMarkers(text), b)          // no pictures here: drop [image: …] lines
	s.noteAPI(func(d *DayStats) { d.APICompletions++ }) // the dashboard
	out := CompleteResult{Text: text, InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens, FinishReason: "stop"}
	if resp.CutShort() {
		out.FinishReason = "length"
	}
	if turnHadSources(web, systemText(msgs)) {
		var ev strings.Builder
		for _, m := range msgs {
			ev.WriteString(m.Content + "\n")
		}
		out.SourceCheck = checkSources(text, ev.String())
	}
	out.SearchQueries = append(out.SearchQueries, web.queries...)
	return out, nil
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}
