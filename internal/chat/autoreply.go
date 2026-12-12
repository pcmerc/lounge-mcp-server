package chat

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
)

// Auto replies: a bot, or a person's stand-in, joins the conversation on its
// own. Each is set per conversation and per participant.
//
//   - A bot with auto replies answers without being @mentioned, including
//     other bots, as often as its setting says. Its model may decline by
//     answering PASS when it has nothing to add (unless it was addressed).
//   - A person's stand-in is a model writing as that person, in their
//     persona's voice, while auto replies are on. Its messages are posted under
//     their name, marked as automatic, and bots answer them as if the person
//     had written them.
//
// Timing: how often (only when addressed, rarely, sometimes, often, every
// message), a random delay before replying (a newer message restarts it, so a
// burst gets one reply), speaking up after a quiet spell, and a cap per hour.
// So that bots and stand-ins can't talk to each other forever, auto replies
// pause after maxAutoChain messages without a person typing, until someone
// does.
const (
	AutoAddressed = "addressed" // only when named, or in a direct conversation
	AutoRarely    = "rarely"
	AutoSometimes = "sometimes"
	AutoOften     = "often"
	AutoAlways    = "always" // every message

	maxAutoChain    = 8
	activityWriting = "writing" // a stand-in writing for a person
	autoPassWord    = "PASS"
)

// quietUnit is how long a "minute" of quiet time is (QuietUnit, for tests).
func (s *Service) quietUnit() time.Duration {
	if s.QuietUnit > 0 {
		return s.QuietUnit
	}
	return time.Minute
}

var autoChance = map[string]float64{AutoAddressed: 0, AutoRarely: 0.15, AutoSometimes: 0.35, AutoOften: 0.65, AutoAlways: 1}

// AutoReply is one participant's auto-reply setting in one conversation.
type AutoReply struct {
	ConversationID string `json:"conversation_id"`
	Kind           string `json:"kind"` // user or bot
	ID             string `json:"id"`   // user id or bot name
	Enabled        bool   `json:"enabled"`
	Often          string `json:"often"`         // addressed, rarely, sometimes, often, always
	DelayMin       int    `json:"delay_min"`     // seconds before replying, at least… (0 and 0 = right away)
	DelayMax       int    `json:"delay_max"`     // …and at most (the Lounge suggests 2–8 for bots, 5–20 for people)
	QuietMinutes   int    `json:"quiet_minutes"` // speak up after this long without messages; 0 = never
	MaxPerHour     int    `json:"max_per_hour"`
	// People only: the model that writes as them, and guidance for it.
	Backend      string    `json:"backend,omitempty"`
	Model        string    `json:"model,omitempty"`
	Instructions string    `json:"instructions,omitempty"`
	SetBy        string    `json:"set_by,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (a AutoReply) key() string { return a.ConversationID + "|" + a.Kind + "|" + a.ID }

// normalize checks the setting and fills in defaults.
func (a *AutoReply) normalize() error {
	if a.Kind != KindUser && a.Kind != KindBot {
		return inputErr("kind must be user or bot")
	}
	if a.Often == "" {
		a.Often = AutoSometimes
		if a.Kind == KindUser {
			a.Often = AutoAddressed
		}
	}
	if _, ok := autoChance[a.Often]; !ok {
		return inputErr("often must be addressed, rarely, sometimes, often or always")
	}
	if a.DelayMin < 0 || a.DelayMax > 3600 || a.DelayMin > a.DelayMax {
		return inputErr("the delay must be 0 to 3600 seconds, shortest first")
	}
	if a.QuietMinutes < 0 || a.QuietMinutes > 24*60 {
		return inputErr("quiet time must be 0 (off) to 1440 minutes")
	}
	switch {
	case a.MaxPerHour == 0:
		a.MaxPerHour = 20
	case a.MaxPerHour < 1 || a.MaxPerHour > 120:
		return inputErr("at most 1 to 120 auto replies an hour")
	}
	if len(a.Instructions) > 2000 || len(a.Model) > 200 {
		return inputErr("instructions or model name too long")
	}
	if a.Kind == KindBot {
		a.Backend, a.Model, a.Instructions = "", "", ""
	}
	return nil
}

// autoTurn tells a bot turn it's an automatic one.
type autoTurn struct {
	addressed, quiet bool
	// open: a message to a room with several bots that names none of them.
	// Every bot gets a turn and decides for itself whether to answer.
	open bool
}

// withOpenTurn marks a reply as one to a message that named no bot.
func withOpenTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, autoTurnKey{}, autoTurn{open: true})
}

type autoTurnKey struct{}

func autoTurnFrom(ctx context.Context) (autoTurn, bool) {
	t, ok := ctx.Value(autoTurnKey{}).(autoTurn)
	return t, ok
}

// autoInstruction is added to the system prompt of an automatic turn.
func (t autoTurn) instruction() string {
	switch {
	case t.open:
		return "\n\nThe latest message doesn't name anyone, and there are several bots here. Answer it if it's meant for everyone " +
			"(a greeting, a question to the room) or for you, or if you have something worthwhile to add; don't repeat what " +
			"another bot has just said. If it's clearly meant for someone else, or you have nothing to add, reply with exactly " + autoPassWord + "."
	case t.quiet:
		return "\n\nThe conversation has been quiet for a while. If you like, say something to get it going again: a question, a thought, " +
			"or something new that fits. If you'd rather stay quiet, reply with exactly " + autoPassWord + "."
	case !t.addressed:
		return "\n\nNobody asked you directly; you're joining in on your own. Reply only if you have something worthwhile to add " +
			"to the latest messages; otherwise reply with exactly " + autoPassWord + "."
	}
	return ""
}

var errAutoPass = errors.New("passed")

func isPass(s string) bool {
	s = strings.Trim(strings.TrimSpace(s), ".!*_\"'`()[]")
	return strings.EqualFold(s, autoPassWord)
}

// autoReplied marks a message written automatically.
func autoReplied(m Message) bool { return m.Data["auto_reply"] == true }

// humanTyped reports whether a person wrote the message themselves.
func humanTyped(m Message) bool { return m.AuthorKind == KindUser && !autoReplied(m) }

// ---------------------------------------------------------------- settings

// SetAutoReply turns auto replies on or off for a participant of a conversation.
func (s *Service) SetAutoReply(ctx context.Context, a AutoReply) (AutoReply, error) {
	if err := a.normalize(); err != nil {
		return AutoReply{}, err
	}
	conv, err := s.store.GetConversation(ctx, a.ConversationID)
	if err != nil {
		return AutoReply{}, err
	}
	if !conv.IsMember(a.Kind, a.ID) {
		return AutoReply{}, inputErr("only someone taking part in this conversation can reply automatically")
	}
	if a.Enabled && !s.FeatureOn(FeatureAutoReplies) {
		return AutoReply{}, featureOff("Auto replies")
	}
	if a.Kind == KindUser && a.Enabled && !s.FeatureOn(FeatureStandIns) {
		return AutoReply{}, featureOff("Replying for people")
	}
	if a.Kind == KindUser && a.Enabled {
		if _, ok := s.chatModel(a.Backend); !ok {
			return AutoReply{}, inputErr("choose a backend for the model that writes for you (%s)", strings.Join(s.backendNames(), ", "))
		}
	}
	out, err := s.store.SetAutoReply(ctx, a)
	if err != nil {
		return AutoReply{}, err
	}
	s.autoState().cancel(a.key())
	if out.Enabled {
		s.scheduleQuiet(out, s.lastMessageTime(ctx, conv.ID))
	}
	return out, nil
}

// AutoReplies lists a conversation's auto-reply settings.
func (s *Service) AutoReplies(ctx context.Context, convID string) ([]AutoReply, error) {
	if _, err := s.store.GetConversation(ctx, convID); err != nil {
		return nil, err
	}
	return s.store.ListAutoReplies(ctx, convID)
}

// StartAutoReplies restores "speak up after a quiet spell" timers after a
// restart. Reply timers for messages in flight are not kept.
func (s *Service) StartAutoReplies(ctx context.Context) error {
	all, err := s.store.ListAutoReplies(ctx, "")
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Enabled && a.QuietMinutes > 0 {
			s.scheduleQuiet(a, s.lastMessageTime(ctx, a.ConversationID))
		}
	}
	return nil
}

func (s *Service) lastMessageTime(ctx context.Context, convID string) time.Time {
	msgs, err := s.store.ListMessages(ctx, convID, MessageQuery{Limit: 1})
	if err != nil || len(msgs) == 0 {
		return time.Now()
	}
	return msgs[0].CreatedAt
}

// ---------------------------------------------------------------- timers

type autoTimers struct {
	mu      sync.Mutex
	pending map[string]*pendingReply
	quiet   map[string]*time.Timer
	sent    map[string][]time.Time
}

type pendingReply struct {
	timer     *time.Timer
	addressed bool
}

func (s *Service) autoState() *autoTimers {
	s.autoOnce.Do(func() {
		s.autos = &autoTimers{pending: map[string]*pendingReply{}, quiet: map[string]*time.Timer{}, sent: map[string][]time.Time{}}
	})
	return s.autos
}

func (t *autoTimers) cancel(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p := t.pending[key]; p != nil {
		p.timer.Stop()
		delete(t.pending, key)
	}
	if q := t.quiet[key]; q != nil {
		q.Stop()
		delete(t.quiet, key)
	}
}

// recent counts a participant's auto replies in the last hour.
func (t *autoTimers) recent(key string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	cut := time.Now().Add(-time.Hour)
	kept := t.sent[key][:0]
	for _, at := range t.sent[key] {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	t.sent[key] = kept
	return len(kept)
}

func (t *autoTimers) record(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent[key] = append(t.sent[key], time.Now())
}

func randomDelay(a AutoReply) time.Duration {
	d := a.DelayMin
	if a.DelayMax > a.DelayMin {
		d += rand.IntN(a.DelayMax - a.DelayMin + 1)
	}
	return time.Duration(d) * time.Second
}

func (s *Service) scheduleQuiet(a AutoReply, last time.Time) {
	t := s.autoState()
	t.mu.Lock()
	defer t.mu.Unlock()
	if q := t.quiet[a.key()]; q != nil {
		q.Stop()
		delete(t.quiet, a.key())
	}
	if !a.Enabled || a.QuietMinutes <= 0 {
		return
	}
	unit := s.quietUnit()
	wait := time.Until(last.Add(time.Duration(a.QuietMinutes) * unit))
	key := a.key()
	t.quiet[key] = time.AfterFunc(max(wait, unit/60), func() { s.autoFire(a, autoTurn{quiet: true}) })
}

// autoOnMessage runs after every message: it restarts quiet timers and
// decides who should answer automatically.
func (s *Service) autoOnMessage(m Message) {
	if m.Kind != MsgMessage || ThreadOf(m) != "" || !s.FeatureOn(FeatureAutoReplies) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfgs, err := s.store.ListAutoReplies(ctx, m.ConversationID)
		if err != nil || len(cfgs) == 0 {
			return
		}
		conv, err := s.store.GetConversation(ctx, m.ConversationID)
		if err != nil || conv.Archived() {
			return
		}
		t := s.autoState()
		for _, a := range cfgs {
			if !a.Enabled {
				continue
			}
			s.scheduleQuiet(a, m.CreatedAt)
			if a.Kind == m.AuthorKind && a.ID == m.AuthorID {
				continue
			}
			// A message a person wrote (or their stand-in) already gets an
			// answer from the bot it names, or the only bot here.
			if a.Kind == KindBot && m.AuthorKind == KindUser && s.normalResponder(&conv, a.ID, m.Content) {
				continue
			}
			addressed := s.addressedTo(&conv, a, m)
			t.mu.Lock()
			p := t.pending[a.key()]
			if p == nil && !addressed && rand.Float64() >= autoChance[a.Often] {
				t.mu.Unlock()
				continue
			}
			if p != nil {
				p.timer.Stop() // a newer message: wait again, then answer the latest
				addressed = addressed || p.addressed
			}
			cfg, turn := a, autoTurn{addressed: addressed}
			t.pending[a.key()] = &pendingReply{addressed: addressed, timer: time.AfterFunc(randomDelay(a), func() {
				t.mu.Lock()
				delete(t.pending, cfg.key())
				t.mu.Unlock()
				s.autoFire(cfg, turn)
			})}
			t.mu.Unlock()
		}
	}()
}

// normalResponder: would this bot answer the message anyway? (The bot it
// names, the only bot here, or, when it names none, every bot: openTurn.)
func (s *Service) normalResponder(conv *Conversation, bot, content string) bool {
	if len(conv.bots()) == 1 && conv.bots()[0] == bot {
		return true
	}
	if !mentionsAnyBot(conv, content) && len(conv.bots()) <= maxOpenBots {
		return true
	}
	label := bot
	if p, ok := conv.find(KindBot, bot); ok {
		label = p.Label()
	}
	return mentioned(content, bot) || mentioned(content, label)
}

// addressedTo: the message names the participant, or it's a direct conversation.
func (s *Service) addressedTo(conv *Conversation, a AutoReply, m Message) bool {
	if conv.Kind == ConvDirect {
		return true
	}
	p, ok := conv.find(a.Kind, a.ID)
	if !ok {
		return false
	}
	return mentioned(m.Content, a.ID) || mentioned(m.Content, p.Label())
}

// autoChain counts messages since a person last typed one.
func autoChain(history []Message) int {
	n := 0
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Kind != MsgMessage {
			continue
		}
		if humanTyped(m) {
			break
		}
		n++
	}
	return n
}

// autoFire makes one automatic reply, if it's still wanted.
func (s *Service) autoFire(a AutoReply, turn autoTurn) {
	if !s.FeatureOn(FeatureAutoReplies) || (a.Kind == KindUser && !s.FeatureOn(FeatureStandIns)) {
		return // switched off by an admin since this was scheduled
	}
	backends := []string{a.Backend} // a stand-in's model
	if a.Kind == KindBot {
		lctx, lcancel := context.WithTimeout(context.Background(), 5*time.Second)
		if b, err := s.store.GetBot(lctx, a.ID); err == nil {
			backends = append(backends, b.Backend)
		}
		lcancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.modelTime(s.ReplyTimeout, backends...))
	defer cancel()
	var after []Bot // bots that answer a stand-in's message, like a person's
	openAfter := false
	var conv Conversation
	func() {
		unlock := s.locks.lock(a.ConversationID)
		defer unlock()
		cur, err := s.store.ListAutoReplies(ctx, a.ConversationID)
		if err != nil {
			return
		}
		found := false
		for _, c := range cur {
			if c.key() == a.key() && c.Enabled {
				a, found = c, true
			}
		}
		if !found {
			return
		}
		if conv, err = s.store.GetConversation(ctx, a.ConversationID); err != nil || conv.Archived() || !conv.IsMember(a.Kind, a.ID) {
			return
		}
		history, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 40})
		if err != nil {
			return
		}
		if n := len(history); n > 0 {
			last := history[n-1]
			if last.AuthorKind == a.Kind && last.AuthorID == a.ID {
				return // it spoke last itself (two queued turns): don't answer itself
			}
			if turn.quiet && time.Since(last.CreatedAt) < time.Duration(a.QuietMinutes)*s.quietUnit()-s.quietUnit()/60 {
				return // someone spoke meanwhile
			}
		} else if !turn.quiet {
			return
		}
		if autoChain(history) >= maxAutoChain {
			s.autoPausedNote(ctx, conv.ID)
			return
		}
		t := s.autoState()
		if t.recent(a.key()) >= a.MaxPerHour {
			return
		}
		actx := context.WithValue(ctx, autoTurnKey{}, turn)
		var msg Message
		if a.Kind == KindBot {
			b, err := s.botByName(ctx, a.ID)
			if err != nil {
				return
			}
			msg, err = s.runBot(actx, &conv, b)
			if err != nil {
				if !errors.Is(err, errAutoPass) && !errors.Is(err, ErrStopped) {
					s.log.Printf("chat: auto reply from %s in %s: %v", b.Name, conv.ID, err)
					s.notice(conv.ID, b.Label()+" couldn't reply: "+truncate(err.Error(), 200), "auto_error")
				}
				return
			}
		} else {
			msg, err = s.standIn(actx, &conv, a, history, turn)
			if err != nil {
				if !errors.Is(err, errAutoPass) && !errors.Is(err, ErrStopped) {
					s.log.Printf("chat: auto reply for %s in %s: %v", a.ID, conv.ID, err)
					s.notice(conv.ID, "The auto reply for "+s.labelIn(&conv, a)+" couldn't be written: "+truncate(err.Error(), 200), "auto_error")
				}
				return
			}
			p := SendParams{ConversationID: conv.ID, User: Participant{ID: a.ID}}
			var open bool
			after, _, open, _ = s.pickResponders(ctx, &conv, p, msg.Content)
			if open {
				openAfter = true
			}
		}
		if msg.ID != "" {
			t.record(a.key())
		}
	}()
	if len(after) > 0 {
		for _, b := range after {
			s.typing(conv.ID, b, true)
		}
		if openAfter {
			s.replyInBackground(conv.ID, after, true, withOpenTurn)
		} else {
			s.replyInBackground(conv.ID, after, true) // set off automatically: no admin-only tools
		}
	}
}

func (s *Service) labelIn(conv *Conversation, a AutoReply) string {
	if p, ok := conv.find(a.Kind, a.ID); ok {
		return p.Label()
	}
	return a.ID
}

// autoPausedNote says once that auto replies are waiting for a person.
// It runs under the conversation's lock, so two turns can't both post it.
func (s *Service) autoPausedNote(ctx context.Context, convID string) {
	latest, err := s.store.ListMessages(ctx, convID, MessageQuery{Limit: 1, IncludeTools: true}) // notes included
	if err != nil || (len(latest) == 1 && latest[0].Kind == MsgEvent && latest[0].Data["event"] == "auto_paused") {
		return
	}
	s.event(ctx, convID, "Auto replies are paused until someone writes a message.", map[string]any{"event": "auto_paused"})
}

// ---------------------------------------------------------------- stand-ins

// standIn writes and posts a message as a person, with their chosen model.
func (s *Service) standIn(ctx context.Context, conv *Conversation, a AutoReply, history []Message, turn autoTurn) (Message, error) {
	ctx = withUsageWho(ctx, "user:"+a.ID)
	cm, ok := s.chatModel(a.Backend)
	if !ok {
		return Message{}, fmt.Errorf("backend %q isn't available", a.Backend)
	}
	if _, ok := conv.find(KindUser, a.ID); !ok {
		return Message{}, errAutoPass
	}
	name, msgs := s.writeAsPrompt(ctx, conv, a.ID, history, a.Instructions, "", turn.instruction())

	ctx, r, done := s.track(ctx, conv.ID, runReply, "user:"+a.ID)
	defer done()
	s.activity(conv.ID, KindUser, a.ID, name, activityWriting, true)
	defer s.activity(conv.ID, KindUser, a.ID, name, activityWriting, false)

	text, model, err := s.writeAs(ctx, cm, a.Model, msgs, name, a.ID)
	if who := s.stoppedBy(r); who != "" {
		s.stopNote(conv.ID, who+" stopped "+name+"'s auto reply.")
		return Message{}, ErrStopped
	}
	if err != nil {
		return Message{}, err
	}
	if text == "" || isPass(text) {
		return Message{}, errAutoPass
	}
	return s.append(ctx, Message{
		ConversationID: conv.ID, AuthorKind: KindUser, AuthorID: a.ID, AuthorName: name,
		Kind: MsgMessage, Content: text,
		Data: map[string]any{"auto_reply": true, "backend": a.Backend, "model": model},
	})
}

// writeAsPrompt builds the request for a model writing a person's next
// message: their persona, the conversation, their standing instructions,
// and (for a suggested reply) what they want to say this time.
func (s *Service) writeAsPrompt(ctx context.Context, conv *Conversation, userID string, history []Message, instructions, want, extra string) (string, []llm.ChatMessage) {
	name := userID
	if p, ok := conv.find(KindUser, userID); ok {
		name = p.Label()
	}
	var prof Profile
	if u, err := s.store.GetUser(ctx, userID); err == nil {
		prof = u.Profile
		if u.DisplayName != "" {
			name = u.DisplayName
		}
	}
	var sys strings.Builder
	fmt.Fprintf(&sys, "You write chat messages for %s, a person in this conversation. Write as %s would, in the first person.", name, name)
	if prof.Persona != "" {
		fmt.Fprintf(&sys, "\n\nWho %s is:\n%s", name, prof.Persona)
	} else if prof.Bio != "" {
		fmt.Fprintf(&sys, "\n\nAbout %s: %s", name, prof.Bio)
	}
	if len(prof.Traits) > 0 {
		fmt.Fprintf(&sys, "\n\nTheir traits: %s.", strings.Join(prof.Traits, ", "))
	}
	if conv.Kind == ConvRoom {
		fmt.Fprintf(&sys, "\n\nThis is the room %q.", conv.Title)
		if conv.Description != "" {
			fmt.Fprintf(&sys, " About it: %s", conv.Description)
		}
	}
	var others []string
	for _, p := range conv.Participants {
		if !(p.Kind == KindUser && p.ID == userID) {
			others = append(others, p.Label())
		}
	}
	if len(others) > 0 {
		fmt.Fprintf(&sys, "\n\nOthers here: %s. Their messages start with their name.", strings.Join(others, ", "))
	}
	if strings.TrimSpace(instructions) != "" {
		fmt.Fprintf(&sys, "\n\n%s's instructions for you:\n%s", name, strings.TrimSpace(instructions))
	}
	fmt.Fprintf(&sys, "\n\nWrite only %s's next message: no name in front, no quotes, nothing about being an AI or writing for someone. "+
		"Keep it natural and about as long as %s's own messages.", name, name)
	if want = strings.TrimSpace(want); want != "" {
		fmt.Fprintf(&sys, "\n\nThis time, %s wants the message to do this: %s", name, want)
	}
	sys.WriteString(extra)

	msgs := []llm.ChatMessage{{Role: llm.RoleSystem, Content: sys.String()}}
	for _, m := range history {
		if m.Kind != MsgMessage {
			continue
		}
		if m.AuthorKind == KindUser && m.AuthorID == userID {
			msgs = append(msgs, llm.ChatMessage{Role: llm.RoleAssistant, Content: contextText(m)})
			continue
		}
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: labelOf(m) + ": " + contextText(m)})
	}
	if msgs[len(msgs)-1].Role != llm.RoleUser {
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: "(It's " + name + "'s turn to write.)"})
	}
	return name, msgs
}

// writeAs runs the request and tidies the answer.
func (s *Service) writeAs(ctx context.Context, cm llm.ChatModel, model string, msgs []llm.ChatMessage, name, userID string) (string, string, error) {
	temp := 0.8
	resp, err := cm.Chat(ctx, llm.ChatRequest{Model: model, Messages: msgs, Temperature: &temp, MaxTokens: 400})
	if err != nil {
		return "", "", &ModelError{Err: err}
	}
	text := strings.TrimSpace(resp.Content)
	for _, n := range []string{name, userID} { // models like to start with "Name:"
		if len(text) > len(n)+1 && strings.EqualFold(text[:len(n)], n) && text[len(n)] == ':' {
			text = strings.TrimSpace(text[len(n)+1:])
		}
	}
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	if len(text) > maxContentLen {
		text = text[:maxContentLen]
	}
	return text, resp.Model, nil
}
