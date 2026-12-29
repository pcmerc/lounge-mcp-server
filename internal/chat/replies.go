package chat

// Replies: a message can answer a particular earlier one. The answer keeps
// a short copy of what it quotes (Data["reply_to"]), so the quote still
// reads right if the original scrolls out of the window or is edited.

import (
	"encoding/json"
	"fmt"
	"strings"
)

// decodeData reads a value from Message.Data (as stored, or after a JSON
// round trip) into out.
func decodeData(raw any, out any) bool {
	b, err := json.Marshal(raw)
	return err == nil && json.Unmarshal(b, out) == nil
}

// ReplyRef is what a reply quotes.
type ReplyRef struct {
	ID         string `json:"id"`
	AuthorKind string `json:"author_kind"`
	AuthorID   string `json:"author_id"`
	AuthorName string `json:"author_name,omitempty"`
	Excerpt    string `json:"excerpt"`
	Seq        int64  `json:"seq,omitempty"`
}

const replyExcerpt = 240

func replyData(m Message) ReplyRef {
	text := strings.Join(strings.Fields(withoutMarkers(m.Content)), " ")
	if text == "" {
		switch {
		case len(ImagesOf(m)) > 0:
			text = "(a picture)"
		case len(DocsOf(m)) > 0:
			text = "(" + DocsOf(m)[0].Name + ")"
		case len(FilesOf(m)) > 0:
			text = "(" + FilesOf(m)[0].Name + ")"
		default:
			text = "(a message)"
		}
	}
	return ReplyRef{ID: m.ID, AuthorKind: m.AuthorKind, AuthorID: m.AuthorID, AuthorName: labelOf(m), Excerpt: truncate(text, replyExcerpt), Seq: m.Seq}
}

// ReplyOf reads what a message replies to.
func ReplyOf(m Message) (ReplyRef, bool) {
	raw, ok := m.Data["reply_to"]
	if !ok {
		return ReplyRef{}, false
	}
	var r ReplyRef
	if !decodeData(raw, &r) || r.ID == "" {
		return ReplyRef{}, false
	}
	return r, true
}

// replyContext is the note a bot reads before a reply's text.
func replyContext(m Message, bot string) string {
	r, ok := ReplyOf(m)
	if !ok {
		return ""
	}
	who := r.AuthorName
	if r.AuthorKind == KindBot && r.AuthorID == bot {
		who = "you"
	}
	return fmt.Sprintf("(replying to %s: \"%s\")\n", who, truncate(r.Excerpt, 160))
}

// mentionsAnyBot: the message @mentions one of the bots here.
func mentionsAnyBot(conv *Conversation, content string) bool {
	for _, name := range conv.bots() {
		label := name
		if bp, ok := conv.find(KindBot, name); ok {
			label = bp.Label()
		}
		if mentioned(content, name) || mentioned(content, label) {
			return true
		}
	}
	return false
}
