package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/media"
)

// Seeing photos people share. Two ways, per bot:
//
//   - VisionDirect: the photos go to the bot's own model with the messages
//     they were shared in. Needs a vision model (llama3.2-vision, gemma3,
//     qwen2.5vl, llava, Claude, GPT-4o, ...).
//   - VisionDescribe: a separate vision model on the same backend describes
//     each photo once; the bot reads the description. Works with text-only
//     models such as role-play fine-tunes.
//
// Descriptions are saved next to the photo, so any bot (and later turns) can
// reuse them; bots without vision see the description when there is one.
const (
	VisionOff      = "off"
	VisionDirect   = "direct"
	VisionDescribe = "describe"

	maxVisionImages   = 4  // photos sent to a model per reply
	visionLookback    = 12 // only photos from this many recent messages
	describeTimeout   = 2 * time.Minute
	activityLooking   = "looking"
	describeSystemMsg = "You describe photos for someone who can't see them. Be concrete and accurate; don't guess names."
	describeAsk       = "Describe this photo in 2 to 4 sentences: who or what is in it and what they're doing, the setting, " +
		"clothing, colours and mood, and any readable text. Plain description only, no preamble."
)

func (b *Bot) visionMode() string {
	switch b.Vision {
	case VisionDirect, VisionDescribe:
		return b.Vision
	}
	return VisionOff
}

// visionState remembers recent failures, so a missing vision model doesn't
// cause an error notice on every message.
type visionState struct {
	mu     sync.Mutex
	failed map[string]time.Time // bot|image -> when describing failed
	warned map[string]bool      // bot|model -> told the conversation it can't see photos
}

var visionMemo = visionState{failed: map[string]time.Time{}, warned: map[string]bool{}}

// sharedPhotos lists uploaded photos in the recent part of a history, newest
// message first.
type sharedPhoto struct {
	msgIndex int
	ref      ImageRef
}

func recentPhotos(history []Message) []sharedPhoto {
	var out []sharedPhoto
	start := max(0, len(history)-visionLookback)
	for i := len(history) - 1; i >= start; i-- {
		for _, r := range ImagesOf(history[i]) {
			if r.Source == SourceUpload {
				out = append(out, sharedPhoto{msgIndex: i, ref: r})
			}
		}
	}
	return out
}

// visionContext prepares what a bot gets to know about shared photos:
// descriptions to show in place of each photo, and (for VisionDirect) the
// pictures themselves, by message index.
func (s *Service) visionContext(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel, history []Message) (map[string]string, map[int][]llm.Image) {
	desc := map[string]string{}
	if s.media == nil {
		return desc, nil
	}
	text := map[string]string{}
	for _, m := range history {
		for _, r := range ImagesOf(m) {
			if r.Source != SourceUpload {
				continue
			}
			if !s.photoOK(conv.ID, r.ID, b) { // for local models only (pictures.go)
				desc[r.ID] = photoNote(localOnlyPhoto, "")
				continue
			}
			text[r.ID] = s.media.PictureText(conv.ID, r.ID)
			if d := s.media.Description(conv.ID, r.ID); d != "" || text[r.ID] != "" {
				desc[r.ID] = photoNote(d, text[r.ID])
			}
		}
	}
	var photos []sharedPhoto
	for _, p := range recentPhotos(history) {
		if s.photoOK(conv.ID, p.ref.ID, b) {
			photos = append(photos, p)
		}
	}
	if len(photos) > maxVisionImages {
		photos = photos[:maxVisionImages]
	}
	switch b.visionMode() {
	case VisionDirect:
		images := map[int][]llm.Image{}
		for i := len(photos) - 1; i >= 0; i-- { // oldest first within a message
			p := photos[i]
			jpg, err := s.media.VisionJPEG(conv.ID, p.ref.ID)
			if err != nil {
				if !errors.Is(err, media.ErrNoVision) {
					s.log.Printf("vision: preparing %s: %v", p.ref.ID, err)
				}
				continue
			}
			images[p.msgIndex] = append(images[p.msgIndex], llm.Image{MIME: "image/jpeg", Data: jpg})
		}
		return desc, images
	case VisionDescribe:
		vm, ok := s.chatModel(b.visionBackend())
		if !ok {
			return desc, nil
		}
		for _, p := range photos {
			if s.media.Description(conv.ID, p.ref.ID) != "" {
				continue
			}
			if s.describerIsCloud(b) && !s.DocCloudOK(convImgScope(conv.ID), p.ref.ID) {
				continue // its describer runs on a cloud service; this photo is for local models only
			}
			if d, err := s.describePhoto(ctx, conv, b, vm, p.ref); err == nil {
				desc[p.ref.ID] = photoNote(d, text[p.ref.ID])
			}
		}
	}
	return desc, nil
}

// visionBackend: where the bot's describing vision model runs.
func (b Bot) visionBackend() string {
	if b.VisionBackend != "" {
		return b.VisionBackend
	}
	return b.Backend
}

// describerIsCloud: the bot's describing model is on a cloud service.
func (s *Service) describerIsCloud(b Bot) bool {
	return b.visionMode() == VisionDescribe && s.cloudBackend(b.visionBackend())
}

// describePhoto has the bot's vision model describe one photo, and saves it.
func (s *Service) describePhoto(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel, ref ImageRef) (string, error) {
	key := b.Name + "|" + ref.ID
	visionMemo.mu.Lock()
	failedAt, failed := visionMemo.failed[key]
	visionMemo.mu.Unlock()
	if failed && time.Since(failedAt) < 10*time.Minute {
		return "", errors.New("recently failed")
	}
	jpg, err := s.media.VisionJPEG(conv.ID, ref.ID)
	if err != nil {
		return "", err
	}
	s.activity(conv.ID, KindBot, b.Name, b.Label(), activityLooking, true)
	defer s.activity(conv.ID, KindBot, b.Name, b.Label(), activityLooking, false)
	dctx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()
	temp := 0.2
	start := time.Now()
	resp, err := cm.Chat(dctx, llm.ChatRequest{
		Model: b.VisionModel, Temperature: &temp, MaxTokens: 300,
		Messages: []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: describeSystemMsg},
			{Role: llm.RoleUser, Content: describeAsk, Images: []llm.Image{{MIME: "image/jpeg", Data: jpg}}},
		},
	})
	text := strings.TrimSpace(resp.Content)
	switch {
	case err == nil && resp.ImagesDropped:
		err = errors.New(b.VisionModel + " isn't a vision model, so it can't see photos")
	case err == nil && text == "":
		err = errors.New(b.VisionModel + " returned an empty description")
	}
	if err != nil {
		visionMemo.mu.Lock()
		visionMemo.failed[key] = time.Now()
		visionMemo.mu.Unlock()
		s.log.Printf("vision: %s describing %s with %s on %s: %v", b.Name, ref.ID, b.VisionModel, b.visionBackend(), err)
		s.notice(conv.ID, b.Label()+" couldn't look at the photo: "+truncate(err.Error(), 200)+
			". Check the vision model in the bot's settings (on Ollama: ollama pull "+b.VisionModel+").", "vision_error")
		return "", err
	}
	text = truncate(text, 1200)
	s.log.Printf("vision: %s described %s with %s in %s", b.Name, ref.ID, b.VisionModel, time.Since(start).Round(time.Millisecond))
	if err := s.media.SaveDescription(conv.ID, ref.ID, text); err != nil {
		s.log.Printf("vision: saving description: %v", err)
	}
	return text, nil
}

// warnNoVision tells a conversation once that a bot's model can't see photos.
func (s *Service) warnNoVision(convID string, b Bot) {
	key := b.Name + "|" + b.Model
	visionMemo.mu.Lock()
	told := visionMemo.warned[key]
	visionMemo.warned[key] = true
	visionMemo.mu.Unlock()
	if told {
		return
	}
	s.notice(convID, b.Label()+"'s model ("+orModel(b.Model)+") can't see photos. In the bot's settings, choose \"Describe photos with another model\" and name a vision model such as gemma3:4b.", "vision_unsupported")
}

// PhotoDescription returns the saved description of a shared photo, if any.
func (s *Service) PhotoDescription(convID, imageID string) string {
	if s.media == nil {
		return ""
	}
	return s.media.Description(convID, imageID)
}
