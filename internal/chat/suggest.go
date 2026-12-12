package chat

import (
	"context"
	"strings"
	"time"
)

// Suggested replies: a model drafts your next message, in your voice, for
// you to edit and send yourself. You can say what it should be about ("say
// yes but ask for Saturday instead"). Nothing is posted.

// DraftParams asks for a suggested reply.
type DraftParams struct {
	ConversationID string `json:"conversation_id"`
	UserID         string `json:"user_id"`
	Prompt         string `json:"prompt"` // what the reply should say or do; empty = whatever fits
	// The model to write with. Empty: the one you chose for auto replies in
	// this conversation, else the model of a bot taking part, else any bot's.
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Draft is a suggested reply.
type Draft struct {
	Text    string `json:"text"`
	Backend string `json:"backend"`
	Model   string `json:"model"`
}

const maxDraftPrompt = 1000

// DraftReply writes a suggested next message for a person.
func (s *Service) DraftReply(ctx context.Context, p DraftParams) (Draft, error) {
	if !s.FeatureOn(FeatureSuggestions) {
		return Draft{}, featureOff("Suggested replies")
	}
	if len(p.Prompt) > maxDraftPrompt {
		return Draft{}, inputErr("say what you want in at most %d characters", maxDraftPrompt)
	}
	conv, err := s.store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		return Draft{}, err
	}
	if !conv.IsMember(KindUser, p.UserID) {
		return Draft{}, inputErr("join the conversation first")
	}
	backend, model, instructions, err := s.draftModel(ctx, &conv, p)
	if err != nil {
		return Draft{}, err
	}
	cm, _ := s.chatModel(backend)
	ctx = withUsageWho(ctx, "user:"+p.UserID)
	history, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 30})
	if err != nil {
		return Draft{}, err
	}
	name, msgs := s.writeAsPrompt(ctx, &conv, p.UserID, history, instructions, p.Prompt, "")
	ctx, cancel := context.WithTimeout(ctx, s.modelTime(2*time.Minute, backend))
	defer cancel()
	text, used, err := s.writeAs(ctx, cm, model, msgs, name, p.UserID)
	if err != nil {
		return Draft{}, err
	}
	if text == "" || isPass(text) {
		return Draft{}, errNoDraft
	}
	if used == "" {
		used = model
	}
	return Draft{Text: text, Backend: backend, Model: used}, nil
}

var errNoDraft = inputErr("the model didn't suggest anything; try again, or say what you want")

// draftModel picks the model for a suggested reply.
func (s *Service) draftModel(ctx context.Context, conv *Conversation, p DraftParams) (backend, model, instructions string, err error) {
	ok := func(b string) bool { _, is := s.chatModel(b); return is }
	if p.Backend != "" {
		if !ok(p.Backend) {
			return "", "", "", inputErr("there's no backend called %q (%s)", p.Backend, strings.Join(s.backendNames(), ", "))
		}
		return p.Backend, p.Model, "", nil
	}
	if cfgs, err := s.store.ListAutoReplies(ctx, conv.ID); err == nil {
		for _, a := range cfgs {
			if a.Kind == KindUser && a.ID == p.UserID && a.Backend != "" && ok(a.Backend) {
				return a.Backend, a.Model, a.Instructions, nil
			}
		}
	}
	for _, name := range conv.bots() {
		if b, err := s.botByName(ctx, name); err == nil && ok(b.Backend) {
			return b.Backend, b.Model, "", nil
		}
	}
	if bots, err := s.store.ListBots(ctx); err == nil {
		for _, b := range bots {
			if ok(b.Backend) {
				return b.Backend, b.Model, "", nil
			}
		}
	}
	return "", "", "", inputErr("there's no model to write with; add a bot first")
}
