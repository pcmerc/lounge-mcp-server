package chat

// Polls: a question with 2–10 answers that people in the conversation vote
// on (one answer, or several when the poll allows). The poll lives in its
// message's Data["poll"], votes included, so it's saved, backed up and
// exported with the message. Changes go out live as a "poll" event.
//
// Bots read polls and their results like any message, and a bot with the
// create_poll tool can start one.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

const (
	PollChanged      = "poll" // live event type
	pollToolName     = "create_poll"
	maxPollOptions   = 10
	maxPollQuestion  = 300
	maxPollOptionLen = 120
)

// PollOption is one answer and who chose it.
type PollOption struct {
	ID    string   `json:"id"`
	Text  string   `json:"text"`
	Votes []string `json:"votes"`
}

// Poll is a question people vote on.
type Poll struct {
	Question string       `json:"question"`
	Options  []PollOption `json:"options"`
	Multi    bool         `json:"multi,omitempty"` // several answers allowed
	Closed   bool         `json:"closed,omitempty"`
}

// PollOf reads a message's poll.
func PollOf(m Message) (Poll, bool) {
	raw, ok := m.Data["poll"]
	if !ok {
		return Poll{}, false
	}
	var p Poll
	if !decodeData(raw, &p) || len(p.Options) == 0 {
		return Poll{}, false
	}
	return p, true
}

func newPoll(question string, options []string, multi bool) (Poll, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return Poll{}, inputErr("ask a question")
	}
	if len(question) > maxPollQuestion {
		return Poll{}, inputErr("the question can be up to %d characters", maxPollQuestion)
	}
	p := Poll{Question: question, Multi: multi}
	seen := map[string]bool{}
	for _, o := range options {
		o = strings.TrimSpace(o)
		if o == "" || seen[strings.ToLower(o)] {
			continue
		}
		if len(o) > maxPollOptionLen {
			return Poll{}, inputErr("answers can be up to %d characters", maxPollOptionLen)
		}
		seen[strings.ToLower(o)] = true
		p.Options = append(p.Options, PollOption{ID: fmt.Sprintf("o%d", len(p.Options)+1), Text: o, Votes: []string{}})
	}
	if len(p.Options) < 2 {
		return Poll{}, inputErr("give at least two different answers")
	}
	if len(p.Options) > maxPollOptions {
		return Poll{}, inputErr("a poll can have up to %d answers", maxPollOptions)
	}
	return p, nil
}

// CreatePoll posts a poll as the given author.
func (s *Service) CreatePoll(ctx context.Context, convID string, author Participant, question string, options []string, multi bool) (Message, error) {
	p, err := newPoll(question, options, multi)
	if err != nil {
		return Message{}, err
	}
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return Message{}, err
	}
	if err := writable(&conv); err != nil {
		return Message{}, err
	}
	if s.EncryptedConversation(conv.ID) {
		return Message{}, inputErr("polls aren't available in encrypted chats")
	}
	who, ok := conv.find(author.Kind, author.ID)
	if !ok {
		return Message{}, inputErr("join the conversation first")
	}
	return s.append(ctx, Message{
		ConversationID: conv.ID, AuthorKind: who.Kind, AuthorID: who.ID, AuthorName: who.Label(),
		Kind: MsgMessage, Content: "📊 " + p.Question, Data: map[string]any{"poll": p},
	})
}

// changePoll applies fn to a poll's message, one change at a time.
func (s *Service) changePoll(ctx context.Context, convID, msgID string, fn func(conv *Conversation, m *Message, p *Poll) error) (Poll, error) {
	unlock := reactionLocks.lock(convID)
	defer unlock()
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return Poll{}, err
	}
	if err := writable(&conv); err != nil {
		return Poll{}, err
	}
	m, err := s.store.GetMessage(ctx, convID, msgID)
	if err != nil {
		return Poll{}, err
	}
	p, ok := PollOf(m)
	if !ok {
		return Poll{}, inputErr("that message isn't a poll")
	}
	if err := fn(&conv, &m, &p); err != nil {
		return Poll{}, err
	}
	data := cloneData(m.Data)
	data["poll"] = p
	m.Data = data
	out, err := s.store.UpdateMessage(ctx, m)
	if err != nil {
		return Poll{}, err
	}
	s.hub.Publish(Event{Type: PollChanged, ConversationID: convID, Message: &out})
	return p, nil
}

// Vote sets the user's answers (none = take their vote back).
func (s *Service) Vote(ctx context.Context, convID, msgID, userID string, optionIDs []string) (Poll, error) {
	return s.changePoll(ctx, convID, msgID, func(conv *Conversation, _ *Message, p *Poll) error {
		if !conv.IsMember(KindUser, userID) {
			return inputErr("join the conversation to vote")
		}
		if p.Closed {
			return inputErr("this poll is closed")
		}
		if len(optionIDs) > 1 && !p.Multi {
			return inputErr("this poll takes one answer")
		}
		chosen := map[string]bool{}
		for _, id := range optionIDs {
			found := false
			for _, o := range p.Options {
				found = found || o.ID == id
			}
			if !found {
				return inputErr("that answer isn't in the poll")
			}
			chosen[id] = true
		}
		for i := range p.Options {
			votes := p.Options[i].Votes[:0:0]
			for _, v := range p.Options[i].Votes {
				if v != userID {
					votes = append(votes, v)
				}
			}
			if chosen[p.Options[i].ID] {
				votes = append(votes, userID)
			}
			p.Options[i].Votes = votes
		}
		return nil
	})
}

// ClosePoll stops voting (or opens it again).
func (s *Service) ClosePoll(ctx context.Context, convID, msgID string, closed bool) (Poll, error) {
	return s.changePoll(ctx, convID, msgID, func(_ *Conversation, _ *Message, p *Poll) error {
		p.Closed = closed
		return nil
	})
}

// pollNote is how a poll reads to bots: the question, answers and votes.
func (s *Service) pollNote(ctx context.Context, m Message) string {
	p, ok := PollOf(m)
	if !ok {
		return ""
	}
	state := "open"
	if p.Closed {
		state = "closed"
	}
	var parts []string
	for _, o := range p.Options {
		names := make([]string, 0, len(o.Votes))
		for _, v := range o.Votes {
			names = append(names, s.userName(ctx, v))
		}
		part := fmt.Sprintf("%q: %d", o.Text, len(o.Votes))
		if len(names) > 0 {
			part += " (" + strings.Join(names, ", ") + ")"
		}
		parts = append(parts, part)
	}
	return fmt.Sprintf("[poll, %s: %s — %s]", state, p.Question, strings.Join(parts, "; "))
}

func (s *Service) userName(ctx context.Context, id string) string {
	if u, err := s.store.GetUser(ctx, id); err == nil {
		return u.Label()
	}
	return id
}

// pollTool lets a bot start a poll in its conversation.
type pollTool struct {
	svc  *Service
	bot  Bot
	conv string
}

func (t *pollTool) Name() string { return pollToolName }
func (t *pollTool) Description() string {
	return "Start a poll in this conversation: a question with 2 to 10 answers people vote on. Use it when asked to, or when the group needs to decide something."
}
func (t *pollTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"question": map[string]any{"type": "string"},
			"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 2, "maxItems": maxPollOptions},
			"multiple": map[string]any{"type": "boolean", "description": "Allow choosing several answers"},
		},
		"required": []string{"question", "options"},
	}
}
func (t *pollTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	return t.RunJSON(ctx, json.RawMessage(strings.Join(args, " ")))
}
func (t *pollTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var p struct {
		Question string   `json:"question"`
		Options  []string `json:"options"`
		Multiple bool     `json:"multiple"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return tools.Result{}, fmt.Errorf("bad arguments: %v", err)
	}
	if _, err := t.svc.CreatePoll(ctx, t.conv, Participant{Kind: KindBot, ID: t.bot.Name}, p.Question, p.Options, p.Multiple); err != nil {
		return tools.Result{}, err
	}
	return tools.Result{Output: "The poll is posted; people can vote on it now. Don't repeat the answers in your reply."}, nil
}

func (s *Service) pollToolDef(b Bot, convID string, set map[string]tools.Tool, defs []llm.ToolDef) []llm.ToolDef {
	t := &pollTool{svc: s, bot: b, conv: convID}
	desc, schema := tools.Describe(t)
	set[pollToolName] = t
	return append(defs, llm.ToolDef{Name: pollToolName, Description: desc, Parameters: schema})
}
