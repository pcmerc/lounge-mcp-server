package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
)

// Learning: a bot gets better at its job from experience, the way optillm's
// system prompt learning does, but kept per bot and in plain view. Every so
// many replies in a room (and, if its owner allows, in direct chats) the bot
// reads the conversation back and suggests a few general lessons: how this
// group likes answers, mistakes to stop making. People can also rate a reply
// 👍 or 👎 with an optional note. Suggested lessons wait for the bot's owner
// (or an admin) to approve, edit or reject them; approved lessons go into the
// bot's instructions for everyone it talks to, which is why nothing is used
// without that review.

// Lesson is one thing a bot has learned.
type Lesson struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Status    string    `json:"status"` // pending, active
	Source    string    `json:"source"` // reflection, feedback, manual
	CreatedAt time.Time `json:"created_at"`
}

// Lessons is a bot's learning record.
type Lessons struct {
	Lessons []Lesson `json:"lessons"`
	Up      int      `json:"up"`   // 👍 ratings
	Down    int      `json:"down"` // 👎 ratings
}

const (
	LessonPending = "pending"
	LessonActive  = "active"

	lessonsPrefix   = "lessons."
	maxActive       = 30
	maxPending      = 30
	maxLessonLen    = 300
	learnEvery      = 15   // bot replies in a conversation between reflections
	lessonsInPrompt = 3000 // characters of lessons in the bot's instructions
)

var (
	lessonsMu  sync.Mutex
	jsonListRe = regexp.MustCompile(`(?s)\[.*\]`)
)

// LessonsFor reads a bot's lessons.
func (s *Service) LessonsFor(ctx context.Context, bot string) (Lessons, error) {
	vals, err := s.rawStore.Settings(ctx)
	if err != nil {
		return Lessons{}, err
	}
	return parseLessons(vals[lessonsPrefix+bot]), nil
}

func parseLessons(raw string) Lessons {
	var l Lessons
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &l)
	}
	if l.Lessons == nil {
		l.Lessons = []Lesson{}
	}
	return l
}

// changeLessons reads, changes and writes a bot's lessons under a lock.
func (s *Service) changeLessons(ctx context.Context, bot string, fn func(*Lessons) error) (Lessons, error) {
	lessonsMu.Lock()
	defer lessonsMu.Unlock()
	l, err := s.LessonsFor(ctx, bot)
	if err != nil {
		return l, err
	}
	if err := fn(&l); err != nil {
		return l, err
	}
	b, _ := json.Marshal(l)
	// The raw store: lessons aren't part of the directory pages reload.
	if err := s.rawStore.SetSetting(ctx, lessonsPrefix+bot, string(b)); err != nil {
		return l, err
	}
	s.forgetSettings()
	return l, nil
}

func newLessonID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func cleanLesson(t string) string {
	t = strings.Join(strings.Fields(strings.TrimSpace(t)), " ")
	t = strings.TrimLeft(t, "-*•0123456789. ")
	return clipRunes(t, maxLessonLen)
}

// similar: the same lesson in other words, roughly (one contains the other).
func similar(a, b string) bool {
	a, b = strings.ToLower(strings.Trim(a, ". ")), strings.ToLower(strings.Trim(b, ". "))
	return a == b || (len(a) > 20 && strings.Contains(b, a)) || (len(b) > 20 && strings.Contains(a, b))
}

// suggestLessons adds new lessons as pending (skipping ones it already has).
func (s *Service) suggestLessons(ctx context.Context, bot, source string, texts []string) (int, error) {
	added := 0
	_, err := s.changeLessons(ctx, bot, func(l *Lessons) error {
		for _, t := range texts {
			t = cleanLesson(t)
			if len(t) < 8 || slices.ContainsFunc(l.Lessons, func(x Lesson) bool { return similar(x.Text, t) }) {
				continue
			}
			l.Lessons = append(l.Lessons, Lesson{ID: newLessonID(), Text: t, Status: LessonPending, Source: source, CreatedAt: time.Now().UTC()})
			added++
		}
		// Too many waiting: the oldest suggestions go.
		for pending(l) > maxPending {
			i := slices.IndexFunc(l.Lessons, func(x Lesson) bool { return x.Status == LessonPending })
			l.Lessons = slices.Delete(l.Lessons, i, i+1)
		}
		return nil
	})
	return added, err
}

func pending(l *Lessons) int {
	n := 0
	for _, x := range l.Lessons {
		if x.Status == LessonPending {
			n++
		}
	}
	return n
}

// PendingLessons counts lessons waiting for review (for the bot directory).
func (s *Service) PendingLessons(bot string) int {
	l := parseLessons(s.CachedSetting(lessonsPrefix + bot))
	return pending(&l)
}

// SaveLesson approves, edits or adds a lesson (empty ID: a new one, active).
func (s *Service) SaveLesson(ctx context.Context, bot string, in Lesson) (Lesson, error) {
	in.Text = cleanLesson(in.Text)
	if len(in.Text) < 3 {
		return Lesson{}, inputErr("write the lesson first")
	}
	if in.Status != LessonPending {
		in.Status = LessonActive
	}
	var out Lesson
	_, err := s.changeLessons(ctx, bot, func(l *Lessons) error {
		active := 0
		for _, x := range l.Lessons {
			if x.Status == LessonActive && x.ID != in.ID {
				active++
			}
		}
		if in.Status == LessonActive && active >= maxActive {
			return inputErr("a bot can keep %d lessons; remove one first", maxActive)
		}
		if in.ID == "" {
			out = Lesson{ID: newLessonID(), Text: in.Text, Status: in.Status, Source: "manual", CreatedAt: time.Now().UTC()}
			l.Lessons = append(l.Lessons, out)
			return nil
		}
		i := slices.IndexFunc(l.Lessons, func(x Lesson) bool { return x.ID == in.ID })
		if i < 0 {
			return ErrNotFound
		}
		l.Lessons[i].Text, l.Lessons[i].Status = in.Text, in.Status
		out = l.Lessons[i]
		return nil
	})
	return out, err
}

// DeleteLesson rejects a suggestion or removes a lesson.
func (s *Service) DeleteLesson(ctx context.Context, bot, id string) error {
	_, err := s.changeLessons(ctx, bot, func(l *Lessons) error {
		i := slices.IndexFunc(l.Lessons, func(x Lesson) bool { return x.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		l.Lessons = slices.Delete(l.Lessons, i, i+1)
		return nil
	})
	return err
}

// ForgetLessons drops a deleted bot's lessons, so a new bot with its name
// starts fresh.
func (s *Service) ForgetLessons(ctx context.Context, bot string) error {
	err := s.rawStore.SetSetting(ctx, lessonsPrefix+bot, "")
	s.forgetSettings()
	return err
}

// lessonsContext is what goes into the bot's instructions.
func (s *Service) lessonsContext(b Bot) string {
	l := parseLessons(s.CachedSetting(lessonsPrefix + b.Name))
	var sb strings.Builder
	for _, x := range l.Lessons {
		if x.Status != LessonActive {
			continue
		}
		line := "\n- " + x.Text
		if sb.Len()+len(line) > lessonsInPrompt {
			break
		}
		sb.WriteString(line)
	}
	if sb.Len() == 0 {
		return ""
	}
	return "Lessons from your past conversations (follow them unless someone asks for something else):" + sb.String()
}

// ---------------------------------------------------------------- learning from conversations

type learnState struct {
	mu      sync.Mutex
	counts  map[string]int  // conversation|bot -> replies since the last reflection
	running map[string]bool // bot -> reflecting now
}

func (s *Service) learner() *learnState {
	s.learnOnce.Do(func() { s.learn = &learnState{counts: map[string]int{}, running: map[string]bool{}} })
	return s.learn
}

// learnsFrom: whether a bot may learn from this conversation.
func learnsFrom(b *Bot, conv *Conversation) bool {
	if !b.Learning {
		return false
	}
	return conv.Kind != ConvDirect || b.LearnDirect
}

// noteReply counts a bot's replies and reflects every learnEvery of them.
func (s *Service) noteReply(conv *Conversation, b Bot) {
	if !learnsFrom(&b, conv) {
		return
	}
	st := s.learner()
	key := conv.ID + "|" + b.Name
	st.mu.Lock()
	st.counts[key]++
	due := st.counts[key] >= learnEvery
	if due {
		st.counts[key] = 0
	}
	st.mu.Unlock()
	if due {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), s.modelTime(5*time.Minute, b.Backend))
			defer cancel()
			if _, err := s.Reflect(ctx, b.Name, conv.ID); err != nil {
				s.log.Printf("chat: %s learning from %s: %v", b.Name, conv.ID, err)
			}
		}()
	}
}

const reflectInstructions = `You are %s, a chatbot. Read this conversation you took part in and decide what you should do differently or keep doing in future conversations: how people like your answers (length, tone, format), what they had to correct or ask twice, what worked well.
Write at most 3 short lessons, each one sentence telling yourself what to do, general enough to help in other conversations.
Never include anyone's name, personal details, private facts or quotes: lessons are shown to everyone you talk to.
Don't repeat these lessons you already have:
%s
Reply with only a JSON list of strings, like ["Keep answers under 100 words unless asked for detail."], or [] if there's nothing new worth learning.`

// Reflect reads a conversation back and suggests lessons. It returns how
// many new ones are waiting for review.
func (s *Service) Reflect(ctx context.Context, botName, convID string) (int, error) {
	b, err := s.botByName(ctx, botName)
	if err != nil {
		return 0, err
	}
	conv, err := s.store.GetConversation(ctx, convID)
	if err != nil {
		return 0, err
	}
	if !learnsFrom(&b, &conv) {
		return 0, nil
	}
	st := s.learner()
	st.mu.Lock()
	if st.running[b.Name] {
		st.mu.Unlock()
		return 0, nil // already reflecting; the next turn will come
	}
	st.running[b.Name] = true
	st.mu.Unlock()
	defer func() { st.mu.Lock(); delete(st.running, b.Name); st.mu.Unlock() }()

	history, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{Limit: 40})
	if err != nil {
		return 0, err
	}
	var tr strings.Builder
	spoke := false
	for _, m := range history {
		if m.Kind != MsgMessage || strings.TrimSpace(m.Content) == "" {
			continue
		}
		who := "Someone"
		switch {
		case m.AuthorKind == KindBot && m.AuthorID == b.Name:
			who, spoke = "You", true
		case m.AuthorKind == KindBot:
			who = "Another bot"
		}
		fmt.Fprintf(&tr, "%s: %s\n", who, truncate(m.Content, 800))
	}
	if !spoke {
		return 0, nil
	}
	return s.askLessons(ctx, b, "reflection", "The conversation (people's names left out):\n\n"+tr.String())
}

// askLessons has the bot's own model write lessons and files them for review.
func (s *Service) askLessons(ctx context.Context, b Bot, source, material string) (int, error) {
	cm, ok := s.chatModel(b.Backend)
	if !ok || b.Backend == "echo" {
		return 0, nil
	}
	have, _ := s.LessonsFor(ctx, b.Name)
	var known strings.Builder
	for _, x := range have.Lessons {
		known.WriteString("- " + x.Text + "\n")
	}
	if known.Len() == 0 {
		known.WriteString("(none yet)\n")
	}
	temp := 0.3
	ctx = withUsageWho(ctx, "bot:"+b.Name)
	resp, err := cm.Chat(ctx, llm.ChatRequest{Model: b.Model, Temperature: &temp, MaxTokens: 500, Messages: []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: fmt.Sprintf(reflectInstructions, b.Label(), known.String())},
		{Role: llm.RoleUser, Content: material},
	}})
	if err != nil {
		return 0, err
	}
	texts := parseLessonList(resp.Content)
	if len(texts) > 3 {
		texts = texts[:3]
	}
	return s.suggestLessons(ctx, b.Name, source, texts)
}

// parseLessonList reads a JSON list of strings, or failing that, bullet lines.
func parseLessonList(text string) []string {
	var out []string
	if m := jsonListRe.FindString(text); m != "" {
		var list []any
		if json.Unmarshal([]byte(m), &list) == nil {
			for _, v := range list {
				if t := str(v); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "• ") {
			out = append(out, strings.TrimSpace(line[2:]))
		}
	}
	return out
}

// ---------------------------------------------------------------- ratings

// RateParams is someone's 👍 or 👎 on a bot's reply.
type RateParams struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	UserID         string `json:"user_id"`
	Rating         string `json:"rating"` // up, down
	Note           string `json:"note"`   // what was good or wrong (optional)
}

// RateReply counts a rating and, for a 👎 or a note, has the bot work out a
// lesson (in the background; it waits for review like the others).
func (s *Service) RateReply(ctx context.Context, p RateParams) error {
	if p.Rating != "up" && p.Rating != "down" {
		return inputErr("rate a reply up or down")
	}
	if len(p.Note) > 1000 {
		return inputErr("keep the note under 1000 characters")
	}
	conv, err := s.store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		return err
	}
	m, err := s.store.GetMessage(ctx, conv.ID, p.MessageID)
	if err != nil {
		return err
	}
	if m.AuthorKind != KindBot || m.Kind != MsgMessage {
		return inputErr("only bots' replies can be rated")
	}
	b, err := s.botByName(ctx, m.AuthorID)
	if err != nil {
		return err
	}
	if !learnsFrom(&b, &conv) {
		return inputErr("%s isn't learning from this conversation", b.Label())
	}
	if _, err := s.changeLessons(ctx, b.Name, func(l *Lessons) error {
		if p.Rating == "up" {
			l.Up++
		} else {
			l.Down++
		}
		return nil
	}); err != nil {
		return err
	}
	note := strings.TrimSpace(p.Note)
	if p.Rating == "up" && note == "" {
		return nil
	}
	// What the reply answered: the message before it.
	asked := ""
	if hist, err := s.store.ListMessages(ctx, conv.ID, MessageQuery{BeforeSeq: m.Seq, Limit: 6}); err == nil {
		for i := len(hist) - 1; i >= 0; i-- {
			if hist[i].Kind == MsgMessage && hist[i].AuthorKind == KindUser {
				asked = hist[i].Content
				break
			}
		}
	}
	verdict := "liked"
	if p.Rating == "down" {
		verdict = "didn't like"
	}
	material := fmt.Sprintf("Someone %s this reply of yours.\n\nThey had said: %s\n\nYou replied: %s\n\nTheir note: %s",
		verdict, truncate(asked, 800), truncate(m.Content, 1500), orNone(note))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.modelTime(3*time.Minute, b.Backend))
		defer cancel()
		if _, err := s.askLessons(ctx, b, "feedback", material); err != nil {
			s.log.Printf("chat: %s learning from a rating: %v", b.Name, err)
		}
	}()
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// LearnNow reflects on the bot's most recent conversations it may learn
// from, for the owner's "Learn now" button.
func (s *Service) LearnNow(ctx context.Context, botName string) (int, error) {
	b, err := s.botByName(ctx, botName)
	if err != nil {
		return 0, err
	}
	if !b.Learning {
		return 0, inputErr("turn on learning for %s first", b.Label())
	}
	convs, err := s.store.ListConversations(ctx, ConversationFilter{ParticipantKind: KindBot, ParticipantID: b.Name, Limit: 20})
	if err != nil {
		return 0, err
	}
	total, tried := 0, 0
	for i := range convs {
		if tried == 3 {
			break
		}
		if !learnsFrom(&b, &convs[i]) {
			continue
		}
		tried++
		n, err := s.Reflect(ctx, b.Name, convs[i].ID)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}
