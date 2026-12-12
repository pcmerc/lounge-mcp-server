package chat

// Link previews: when someone's message has a link, the server reads that
// page's title, description and picture and adds a card to the message.
// The picture is downloaded once and kept with the conversation (checked and
// stripped like an upload), so people's browsers never contact the linked
// site. Only people's messages, only the first link, never in encrypted
// chats, and only public addresses (websearch.FetchPreview).

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/websearch"
)

const PreviewAdded = "preview" // live event type

// LinkPreview is the card on a message.
type LinkPreview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Site        string `json:"site,omitempty"`
	ImageID     string `json:"image_id,omitempty"`
	ImageExt    string `json:"image_ext,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
}

var previewLinkRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// firstLink finds the first web address in a message.
func firstLink(text string) string {
	for _, m := range previewLinkRe.FindAllString(text, 5) {
		m = strings.TrimRight(m, ".,;:!?*_~")
		for strings.HasSuffix(m, ")") && strings.Count(m, "(") < strings.Count(m, ")") {
			m = m[:len(m)-1]
		}
		for strings.HasSuffix(m, "]") {
			m = m[:len(m)-1]
		}
		if len(m) > 12 && len(m) < 2000 {
			return m
		}
	}
	return ""
}

type previewCache struct {
	mu sync.Mutex
	m  map[string]cachedPreview
}

type cachedPreview struct {
	p   websearch.Preview
	err error
	at  time.Time
}

var previews = &previewCache{m: map[string]cachedPreview{}}

func (c *previewCache) get(ctx context.Context, url string) (websearch.Preview, error) {
	c.mu.Lock()
	if e, ok := c.m[url]; ok && time.Since(e.at) < time.Hour {
		c.mu.Unlock()
		return e.p, e.err
	}
	c.mu.Unlock()
	p, err := fetchPreview(ctx, url)
	c.mu.Lock()
	if len(c.m) > 500 {
		c.m = map[string]cachedPreview{}
	}
	c.m[url] = cachedPreview{p, err, time.Now()}
	c.mu.Unlock()
	return p, err
}

// At most previewsPerHour pages fetched for one person's messages an hour,
// and previewSlots at once for everyone: links can't make the server a
// page-fetching machine.
const previewsPerHour = 60

var (
	previewSlots = make(chan struct{}, 4)
	previewMu    sync.Mutex
	previewTimes = map[string][]time.Time{}
)

func previewAllowed(user string) bool {
	previewMu.Lock()
	defer previewMu.Unlock()
	cut := time.Now().Add(-time.Hour)
	recent := previewTimes[user][:0]
	for _, t := range previewTimes[user] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= previewsPerHour {
		previewTimes[user] = recent
		return false
	}
	previewTimes[user] = append(recent, time.Now())
	if len(previewTimes) > 10000 { // forget people who haven't posted links lately
		for k, ts := range previewTimes {
			if len(ts) == 0 || ts[len(ts)-1].Before(cut) {
				delete(previewTimes, k)
			}
		}
	}
	return true
}

// fetchPreview is replaceable in tests.
var fetchPreview = websearch.FetchPreview
var fetchPreviewImage = websearch.FetchImage

// previewLater adds a link card to a person's message, in the background.
func (s *Service) previewLater(m Message) {
	if !s.FeatureOn(FeatureLinkPreviews) || IsEncrypted(m) || m.AuthorKind != KindUser || m.Kind != MsgMessage {
		return
	}
	link := firstLink(m.Content)
	if link == "" || !previewAllowed(m.AuthorID) {
		return
	}
	go func() {
		previewSlots <- struct{}{} // a few at a time
		defer func() { <-previewSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		p, err := previews.get(ctx, link)
		if err != nil {
			return // no card; nothing to tell anyone
		}
		lp := LinkPreview{URL: p.URL, Title: p.Title, Description: p.Description, Site: p.Site}
		if p.Image != "" && s.media != nil {
			if data, err := fetchPreviewImage(ctx, p.Image, 5<<20); err == nil {
				if up, err := s.media.SaveUpload(m.ConversationID, data); err == nil {
					lp.ImageID, lp.ImageExt, lp.Width, lp.Height = up.ID, up.Ext, up.Width, up.Height
				}
			}
		}
		unlock := reactionLocks.lock(m.ConversationID)
		defer unlock()
		cur, err := s.store.GetMessage(ctx, m.ConversationID, m.ID)
		if err != nil || cur.Content != m.Content { // deleted or edited meanwhile
			if lp.ImageID != "" {
				s.media.DeleteMedia(m.ConversationID, lp.ImageID)
			}
			return
		}
		data := cloneData(cur.Data)
		if data == nil {
			data = map[string]any{}
		}
		data["preview"] = lp
		cur.Data = data
		out, err := s.store.UpdateMessage(ctx, cur)
		if err != nil {
			return
		}
		s.hub.Publish(Event{Type: PreviewAdded, ConversationID: m.ConversationID, Message: &out})
	}()
}

// PreviewOf reads a message's link card.
func PreviewOf(m Message) (LinkPreview, bool) {
	raw, ok := m.Data["preview"]
	if !ok {
		return LinkPreview{}, false
	}
	var p LinkPreview
	return p, decodeData(raw, &p) && p.URL != ""
}
