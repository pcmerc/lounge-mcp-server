package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Email notifications for people who are away. Someone who turned them on
// (Your profile → Notifications) and has a confirmed address gets an email
// when, while they're away, someone messages them directly, @mentions them,
// or (if they want) a bot replies in their direct chat.
//
// "Away" means no page of theirs has talked to the server for awayAfter:
// open pages check in every few seconds while they're on screen. Emails wait
// firstDelay (so a quick return sends nothing), gather everything that
// arrives meanwhile, and go out at most once per minGap per person.

var (
	awayAfter  = 3 * time.Minute
	firstDelay = 2 * time.Minute
	minGap     = 30 * time.Minute
)

const maxNotes = 10 // conversations listed in one email

type notifier struct {
	mu      sync.Mutex
	seen    map[string]time.Time // user -> last time a page of theirs checked in
	pending map[string]*pendingMail
	lastAt  map[string]time.Time // user -> last email sent
}

type pendingMail struct {
	notes map[string]*convNote
	order []string
	timer *time.Timer
}

type convNote struct {
	ConvID, Where string
	Count         int
	From          []string
	Preview       string
	Why           string // direct, mention, bot
}

func newNotifier() *notifier {
	return &notifier{seen: map[string]time.Time{}, pending: map[string]*pendingMail{}, lastAt: map[string]time.Time{}}
}

func (n *notifier) markSeen(id string) {
	n.mu.Lock()
	n.seen[id] = time.Now()
	n.mu.Unlock()
}

// seenWithin: a page of theirs checked in within d.
func (n *notifier) seenWithin(id string, d time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return time.Since(n.seen[id]) < d
}

func (n *notifier) away(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return time.Since(n.seen[id]) >= awayAfter
}

// onMessage runs for every stored message; the work happens in the background.
func (g *Gateway) onMessage(m chat.Message) {
	if m.Kind != chat.MsgMessage || (m.AuthorKind != chat.KindUser && m.AuthorKind != chat.KindBot) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		g.queueNotes(ctx, m)
	}()
}

func (g *Gateway) queueNotes(ctx context.Context, m chat.Message) {
	_, mailOK := g.mailConfig(ctx)
	c, err := g.chat.Store().GetConversation(ctx, m.ConversationID)
	if err != nil || c.Archived() {
		return
	}
	author := m.AuthorName
	if author == "" {
		author = m.AuthorID
	}
	for _, p := range c.Participants {
		if p.Kind != chat.KindUser {
			continue
		}
		if m.AuthorKind == chat.KindUser && p.ID == m.AuthorID {
			g.videoDone(ctx, c, m, p.ID) // their own clip, finished
			continue
		}
		why := ""
		switch {
		case c.Kind == chat.ConvDirect && m.AuthorKind == chat.KindUser:
			why = "direct"
		case c.Kind == chat.ConvDirect, chat.IsConsole(&c):
			why = "bot"
		default:
			u, err := g.chat.Store().GetUser(ctx, p.ID)
			if err == nil && (chat.Mentioned(m.Content, u.ID) || (u.DisplayName != "" && chat.Mentioned(m.Content, u.DisplayName))) {
				why = "mention"
			}
		}
		if why == "" {
			continue
		}
		u, err := g.chat.Store().GetUser(ctx, p.ID)
		if err != nil || u.Notify == nil {
			continue
		}
		if (why == "direct" && !u.Notify.Direct) || (why == "mention" && !u.Notify.Mentions) || (why == "bot" && !u.Notify.Bots) {
			continue
		}
		if g.chat.Muted(u.ID, c.ID) {
			continue
		}
		if mine, err := g.chat.Store().UserArchived(ctx, u.ID); err == nil {
			if _, archived := mine[c.ID]; archived {
				continue
			}
		}
		if u.Notify.Push { // on their devices, right away
			title := author
			if c.Kind != chat.ConvDirect {
				title = author + " in " + orStr(c.Title, "a conversation")
			}
			body := "New message"
			if why == "mention" {
				body = "Mentioned you"
			}
			if t := clipText(strings.Join(strings.Fields(m.Content), " "), 180); u.Notify.Preview && t != "" {
				body = t // a message with only pictures or files keeps "New message"
			}
			g.pushNote(ctx, u, c.ID, title, body)
		}
		if !mailOK || !u.Notify.Email || u.Email == "" || !u.EmailVerified || !g.notify.away(p.ID) {
			continue
		}
		where := c.Title
		if c.Kind == chat.ConvDirect {
			where = "your direct chat with " + author
		} else if where == "" {
			where = "a conversation"
		}
		preview := ""
		if u.Notify.Preview {
			preview = clipText(strings.Join(strings.Fields(m.Content), " "), 200)
		}
		g.addNote(u.ID, convNote{ConvID: c.ID, Where: where, Count: 1, From: []string{author}, Preview: preview, Why: why})
	}
}

// videoDone tells someone their clip is ready (videos are posted as the
// person who asked for them), on their devices.
func (g *Gateway) videoDone(ctx context.Context, c chat.Conversation, m chat.Message, userID string) {
	video := false
	for _, r := range chat.ImagesOf(m) {
		video = video || r.IsVideo()
	}
	if !video || time.Since(m.CreatedAt) > time.Minute {
		return
	}
	u, err := g.chat.Store().GetUser(ctx, userID)
	if err != nil || u.Notify == nil || !u.Notify.Push || !u.Notify.Bots {
		return
	}
	g.pushNote(ctx, u, c.ID, "Your video is ready", orStr(c.Title, "in your conversation"))
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func (g *Gateway) addNote(userID string, note convNote) {
	n := g.notify
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.pending[userID]
	if p == nil {
		p = &pendingMail{notes: map[string]*convNote{}}
		n.pending[userID] = p
	}
	if have := p.notes[note.ConvID]; have != nil {
		have.Count++
		if !contains(have.From, note.From[0]) {
			have.From = append(have.From, note.From[0])
		}
		if have.Why != "mention" && note.Why == "mention" {
			have.Why = "mention"
		}
	} else if len(p.order) < maxNotes {
		p.notes[note.ConvID] = &note
		p.order = append(p.order, note.ConvID)
	}
	if p.timer == nil {
		wait := firstDelay
		if next := n.lastAt[userID].Add(minGap); time.Until(next) > wait {
			wait = time.Until(next)
		}
		p.timer = time.AfterFunc(wait, func() { g.flushNotes(userID) })
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// flushNotes sends what gathered, unless they came back meanwhile.
func (g *Gateway) flushNotes(userID string) {
	n := g.notify
	n.mu.Lock()
	p := n.pending[userID]
	delete(n.pending, userID)
	back := time.Since(n.seen[userID]) < awayAfter
	if p != nil && !back {
		n.lastAt[userID] = time.Now()
	}
	n.mu.Unlock()
	if p == nil || back || len(p.order) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, ok := g.mailConfig(ctx)
	if !ok {
		return
	}
	u, err := g.chat.Store().GetUser(ctx, userID)
	if err != nil || u.Notify == nil || !u.Notify.Email || u.Email == "" || !u.EmailVerified {
		return // turned off meanwhile
	}
	notes := make([]*convNote, 0, len(p.order))
	for _, id := range p.order {
		notes = append(notes, p.notes[id])
	}
	subject, body := notesEmail(u, notes, c.BaseURL)
	_ = g.sendMail(ctx, c, u.Email, u.Label(), subject, body)
}

func notesEmail(u chat.User, notes []*convNote, base string) (string, string) {
	base = strings.TrimRight(base, "/")
	line := func(x *convNote) string {
		who := strings.Join(x.From, ", ")
		what := map[string]string{"direct": "messaged you", "mention": "mentioned you in " + x.Where, "bot": "replied in " + x.Where}[x.Why]
		if x.Why == "direct" && x.Count > 1 {
			what = fmt.Sprintf("sent you %d messages", x.Count)
		} else if x.Count > 1 {
			what += fmt.Sprintf(" (%d new messages)", x.Count)
		}
		return who + " " + what
	}
	var subject string
	if len(notes) == 1 {
		subject = line(notes[0])
	} else {
		subject = fmt.Sprintf("%d conversations are waiting for you", len(notes))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Hi %s,\n\nWhile you were away from the Lounge:\n", u.Label())
	for _, x := range notes {
		fmt.Fprintf(&b, "\n• %s", line(x))
		if x.Preview != "" {
			fmt.Fprintf(&b, ":\n  “%s”", x.Preview)
		}
		fmt.Fprintf(&b, "\n  Open it: %s/#%s\n", base, x.ConvID)
	}
	b.WriteString("\nYou get these emails because you turned them on. To change or stop them, open the Lounge and go to Your profile → Notifications.")
	b.WriteString(signature)
	return clipText("Lounge: "+strings.Join(strings.Fields(subject), " "), 150), b.String()
}

// ---------------------------------------------------------------- settings

func init() {
	methods["setMyNotifications"] = (*Gateway).setMyNotifications
}

func (g *Gateway) setMyNotifications(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.NotifyPrefs
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Email && (me.Email == "" || !me.EmailVerified) {
		return nil, badParams("Confirm an email address first (Your profile → Email).")
	}
	u := *me
	if p.Email || p.Push {
		u.Notify = &p
	} else {
		u.Notify = nil
	}
	if _, e := g.call(ctx, "updateUser", chat.User{ID: me.ID, DisplayName: me.DisplayName, Profile: u.Profile}); e != nil {
		return nil, e
	}
	_, mailReady := g.mailConfig(ctx)
	return map[string]any{"notify": u.Notify, "mail_ready": mailReady}, nil
}
