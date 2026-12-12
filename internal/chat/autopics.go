package chat

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/llm"
)

// Automatic pictures: the server, not the model, decides when a bot shows a
// picture. That works with any model, including ones that never use tools or
// [image: ...] markers on their own.
const (
	AutoOff      = "off"
	AutoRequests = "requests" // when someone asks to see something
	AutoMoments  = "moments"  // when asked, and at good moments in the conversation

	defaultImageEvery = 4
	promptWriterMsg   = "You write prompts for an AI image generator (Stable Diffusion)."
)

// requestRe spots someone asking to see a picture: "send me a pic of…",
// "draw the beach", "what do you look like?", "show me yourself". It is
// deliberately strict: a false alarm costs a slow, unwanted picture.
var requestRe = regexp.MustCompile(`(?i)` +
	`\b(?:send|show|share|draw|paint|sketch|make|create|generate|take|snap|post|give)\b[^.?!\n]{0,40}?\b(?:pics?|pictures?|photos?|images?|selfies?|drawings?|paintings?|portraits?|sketch(?:es)?|snapshots?|snaps?)\b` +
	`|\b(?:draw|paint|sketch|illustrate)\s+(?:me|us|a|an|the|your|yourself|my|our|it|this|that|him|her|them)\b` +
	`|\bshow (?:me|us) (?:yourself|your (?:face|outfit|look)|what (?:you|it|they|he|she|this|that) looks? like)\b` +
	`|\bwhat (?:do|does|did) (?:you|he|she|it|they|this|that|your \w+) look like\b` +
	`|\b(?:can|could|may) (?:i|we) see (?:you|yourself|a (?:pic|picture|photo|selfie))\b` +
	`|\b(?:pics?|pictures?|photos?|images?|selfies?) (?:of|please|pls)\b`)

// AskedForPicture reports whether a message asks to see a picture.
func AskedForPicture(text string) bool { return requestRe.MatchString(text) }

func (b *Bot) autoMode() string {
	if b.ImageBackend == "" {
		return AutoOff
	}
	switch b.ImageAuto {
	case AutoRequests, AutoMoments:
		return b.ImageAuto
	}
	return AutoOff
}

func (b *Bot) imageEvery() int {
	if b.ImageEvery <= 0 {
		return defaultImageEvery
	}
	return b.ImageEvery
}

// autoPicture runs after a bot's reply is posted. It decides whether to add a
// picture, has the bot's own model write the image prompt, and posts the
// picture as the bot's next message.
func (s *Service) autoPicture(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel, history []Message, reply Message) {
	mode := b.autoMode()
	if mode == AutoOff || !s.picturesOn() {
		return
	}
	var asker *Message // the message the bot was answering
	for i := len(history) - 1; i >= 0; i-- {
		if m := history[i]; !(m.AuthorKind == KindBot && m.AuthorID == b.Name) && m.Kind == MsgMessage {
			asker = &history[i]
			break
		}
	}
	requested := asker != nil && AskedForPicture(asker.Content)
	if !requested {
		if mode != AutoMoments || !s.dueForPicture(b, history, reply) {
			return
		}
	}

	prompt, ok := s.writeImagePrompt(ctx, conv, b, cm, history, reply, asker, requested)
	if !ok {
		return
	}
	cfg, err := s.backendFor(ctx, b.ImageBackend)
	if err != nil {
		s.notice(conv.ID, b.Label()+" wanted to share a picture, but "+err.Error(), "image_error")
		return
	}
	if ctx.Err() != nil {
		return
	}
	ref, err := s.botRender(ctx, conv.ID, b, cfg, imagegen.Request{Prompt: b.styled(prompt), Shape: shapeFor(prompt)})
	if err != nil {
		if ctx.Err() != nil { // stopped
			return
		}
		s.log.Printf("chat: automatic picture for %s in %s: %v", b.Name, conv.ID, err)
		s.notice(conv.ID, b.Label()+"'s picture couldn't be created: "+truncate(err.Error(), 200), "image_error")
		return
	}
	ref.Prompt = prompt
	if _, err := s.append(ctx, Message{
		ConversationID: conv.ID, AuthorKind: KindBot, AuthorID: b.Name, AuthorName: b.Label(),
		Kind: MsgMessage, Content: "",
		Data: map[string]any{"images": imagesData([]ImageRef{ref}), "auto": true, "requested": requested},
	}); err != nil {
		s.log.Printf("chat: posting automatic picture: %v", err)
	}
}

// dueForPicture: at least ImageEvery of the bot's replies since its last picture.
func (s *Service) dueForPicture(b Bot, history []Message, reply Message) bool {
	since := 1 // the reply just posted
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.AuthorKind != KindBot || m.AuthorID != b.Name {
			continue
		}
		if len(ImagesOf(m)) > 0 {
			return since >= b.imageEvery()
		}
		since++
	}
	// No picture in the window: count from the start of the conversation window.
	return since >= b.imageEvery()
}

// writeImagePrompt asks the bot's model for an image prompt. For "moments"
// it may answer NO, meaning no picture fits right now.
func (s *Service) writeImagePrompt(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel, history []Message, reply Message, asker *Message, requested bool) (string, bool) {
	var t strings.Builder
	start := max(0, len(history)-8)
	for _, m := range append(append([]Message{}, history[start:]...), reply) {
		if m.Kind != MsgMessage {
			continue
		}
		fmt.Fprintf(&t, "%s: %s\n", labelOf(m), truncate(contextText(m), 600))
	}

	var ask strings.Builder
	fmt.Fprintf(&ask, "Here is the latest part of a conversation:\n\n%s\n", t.String())
	if b.Appearance != "" {
		fmt.Fprintf(&ask, "If %s appears in the picture, %s looks like this: %s\n\n", b.Label(), b.Label(), b.Appearance)
	}
	const format = "the image prompt only: a comma-separated list of concrete visual details " +
		"(who or what is shown, setting, clothing, pose, lighting, framing, style), under 60 words, no sentences or explanations"
	if requested {
		fmt.Fprintf(&ask, "%s asked %s for a picture. Write the prompt for the picture %s sends back. Reply with %s.",
			labelOf(*asker), b.Label(), b.Label(), format)
	} else {
		fmt.Fprintf(&ask, "Would showing a picture right now make this conversation better, for example a new place, an outfit, "+
			"or something being described in detail? If not, reply with exactly NO. If yes, reply with %s.", format)
	}

	temp := 0.4
	resp, err := cm.Chat(ctx, llm.ChatRequest{
		Model: b.Model, Temperature: &temp, MaxTokens: 160,
		Messages: []llm.ChatMessage{{Role: llm.RoleSystem, Content: promptWriterMsg}, {Role: llm.RoleUser, Content: ask.String()}},
	})
	if err != nil {
		s.log.Printf("chat: writing image prompt for %s: %v", b.Name, err)
		if requested { // fall back to what was asked for
			return fallbackPrompt(asker.Content), true
		}
		return "", false
	}
	out := cleanPrompt(resp.Content)
	if echoesAsk(out) { // it answered with the question: not a picture
		s.log.Printf("chat: %s's model repeated the picture question instead of answering it", b.Name)
		out = ""
	}
	if !requested && (out == "" || isNo(out)) {
		return "", false
	}
	if out == "" || isNo(out) {
		return fallbackPrompt(asker.Content), true
	}
	return out, true
}

var (
	promptLabelRe = regexp.MustCompile(`(?i)^\s*(?:image\s+)?prompt\s*:\s*`)
	fenceRe       = regexp.MustCompile("`+")
)

// cleanPrompt keeps the first block of the model's answer and strips labels,
// quotes and markdown.
func cleanPrompt(s string) string {
	s = fenceRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n\n"); i > 0 {
		s = s[:i]
	}
	s = promptLabelRe.ReplaceAllString(s, "")
	s = strings.Trim(strings.ReplaceAll(s, "\n", ", "), " \"'*_")
	s = inlineRe.ReplaceAllString(s, "$1") // a model may answer with [image: ...]
	if len(s) > 600 {
		s = s[:600]
	}
	return strings.TrimSpace(s)
}

// echoesAsk: a "prompt" that's the instructions it was given, copied back
// ("If showing a picture … reply with the image prompt only …").
func echoesAsk(p string) bool {
	l := strings.ToLower(p)
	n := 0
	for _, w := range []string{"reply with", "image prompt", "comma-separated", "exactly no", "otherwise", "would showing a picture",
		"showing a picture", "make this conversation better", "who or what is shown", "no sentences or explanations", "under 60 words"} {
		if strings.Contains(l, w) {
			n++
		}
	}
	return n >= 2
}

func isNo(s string) bool {
	f := strings.ToLower(strings.Trim(strings.Fields(s + " x")[0], ".,!\"'"))
	return f == "no" || f == "none"
}

func fallbackPrompt(request string) string {
	return truncate(cleanPrompt(request), 400)
}

// shapeFor picks an orientation from the prompt's wording.
func shapeFor(prompt string) imagegen.Shape {
	p := strings.ToLower(prompt)
	switch {
	case strings.Contains(p, "selfie") || strings.Contains(p, "portrait") || strings.Contains(p, "full body") || strings.Contains(p, "full-body"):
		return imagegen.Portrait
	case strings.Contains(p, "landscape") || strings.Contains(p, "panorama") || strings.Contains(p, "wide shot") || strings.Contains(p, "scenery") || strings.Contains(p, "vista"):
		return imagegen.Landscape
	}
	return imagegen.Square
}
