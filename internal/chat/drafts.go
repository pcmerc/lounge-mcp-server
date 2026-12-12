package chat

// Drafts: a bot's reply shown while the model is still writing it. The
// model's text so far goes out as "draft" events (a few times a second at
// most); the finished reply is posted as usual and takes the draft's place.
// Drafts aren't stored: someone who opens the conversation midway sees the
// next one, or the finished reply.

import (
	"strings"
	"sync"
	"time"
)

// DraftEventType is the hub event for drafts.
const DraftEventType = "draft"

const (
	draftEvery = 150 * time.Millisecond
	draftMax   = 6000 // longer drafts send only their end
)

type draft struct {
	s      *Service
	convID string
	bot    Bot
	auto   bool       // an auto turn may answer "pass": don't show that
	thread string     // the thread it's answering in
	leak   *setupLeak // never show the bot repeating its setup (leak.go)

	mu   sync.Mutex
	last time.Time
	sent bool
}

func (s *Service) newDraft(convID string, b Bot, auto bool, thread string) *draft {
	if !s.FeatureOn(FeatureStreaming) {
		return nil
	}
	return &draft{s: s, convID: convID, bot: b, auto: auto, thread: thread}
}

// update is the llm.ChatRequest OnText callback.
func (d *draft) update(soFar string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.last) < draftEvery {
		return
	}
	text := d.shown(soFar)
	if text == "" {
		return
	}
	d.last, d.sent = time.Now(), true
	e := Event{Type: DraftEventType, ConversationID: d.convID, Bot: d.bot.Name, Name: d.bot.Label(), Text: text, Active: true, Thread: d.thread}
	if len(text) > draftMax {
		cut := len(text) - draftMax
		for cut < len(text) && !utf8Start(text[cut]) {
			cut++
		}
		e.Text, e.Cut = text[cut:], true
	}
	d.s.hub.Publish(e)
}

// end takes the draft away (the reply, an error notice or tool calls come
// next). It's safe to call more than once, and on nil.
func (d *draft) end() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.sent {
		return
	}
	d.sent, d.last = false, time.Time{}
	d.s.hub.Publish(Event{Type: DraftEventType, ConversationID: d.convID, Bot: d.bot.Name, Name: d.bot.Label()})
}

func (d *draft) onText() func(string) {
	if d == nil {
		return nil
	}
	return d.update
}

// shown is what a draft shows of the text so far: as the reply will read,
// without picture lines (even half-written ones), and nothing yet of what
// could still turn out to be an auto turn's "pass".
func (d *draft) shown(soFar string) string {
	t := soFar
	if i := d.leak.at(t); i >= 0 {
		t = t[:i]
	} else if i := strings.LastIndexByte(t, '\n'); roleHeaderRe.MatchString(t[i+1:]) || (i < 0 && len(t) < 16 && strings.HasPrefix("system", strings.ToLower(strings.TrimSpace(t)))) {
		t = t[:max(i, 0)] // a "System:" line being written
	}
	t = cleanReply(t, d.bot)
	if d.auto && len(t) < len(autoPassWord)+4 {
		return ""
	}
	t = d.s.stripPictureMarkers(t)
	if !d.s.FeatureOn(FeaturePictureMarkers) {
		t = cutOpenMarker(t)
	}
	return strings.TrimSpace(t)
}

// cutOpenMarker drops a [image: / [video: line that's still being written.
func cutOpenMarker(t string) string {
	i := strings.LastIndex(t, "[")
	if i < 0 || strings.Contains(t[i:], "]") {
		return t
	}
	head := strings.ToLower(strings.TrimLeft(t[i+1:], " "))
	for _, w := range []string{"image", "img", "picture", "photo", "video"} {
		if strings.HasPrefix(head, w) || strings.HasPrefix(w, head) {
			return strings.TrimRight(strings.TrimRight(t[:i], "*_`!> \t"), "\n")
		}
	}
	return t
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
