package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/imagegen"
	"mcpserver/internal/media"
	"mcpserver/internal/tools"
)

// Image modes for bots.
const (
	ImageOff    = "off"
	ImageTool   = "tool"   // the bot calls a generate_image tool (needs a tool-calling model)
	ImageInline = "inline" // the bot writes [image: ...] in its reply (works with any model)

	imageToolName          = "generate_image"
	defaultImageMax        = 4 // pictures per reply, unless the bot says otherwise
	maxImageMax            = 8
	maxPromptLen           = 1000
	activityThinking       = "thinking"
	activityModelQueued    = "queued"    // waiting for a busy model provider
	activityModelReloading = "reloading" // the model kept answering nothing; it's being reloaded
	activityPainting       = "painting"
	inlineInstructions     = "You can show pictures. To share one, put [image: a detailed visual description] on its own line " +
		"and it will be turned into a picture for everyone here. Describe what should be seen, not what you feel about it. " +
		"Only do this when someone asks for a picture or one would clearly help. When asked for several, write one [image: ...] " +
		"line per picture, each different (pose, setting, angle or outfit), at most %d in one reply; never promise more pictures than you include. " +
		"Earlier pictures are shown to you as (picture: description, seed N). To make another that keeps the look of an earlier one, reuse its seed: " +
		"[image: new description | seed=N], or seed=last for the latest picture. Add | variation=0.3 for a close variation " +
		"(0.1 = nearly the same, 0.6 = quite different). You can also add | steps=30, | cfg=6, | sampler=NAME or | shape=portrait."
)

// imageMax is how many pictures the bot may share in one reply.
func (b *Bot) imageMax() int {
	if b.ImageMax <= 0 {
		return defaultImageMax
	}
	return min(b.ImageMax, maxImageMax)
}

// emptyItemRe matches list items left empty once picture markers are taken
// out ("1. ", "- ", "• ").
var emptyItemRe = regexp.MustCompile(`(?m)^[ \t]*(?:\d{1,3}[.)]|[-*•>])[ \t]*$\n?`)

// inlineRe finds a bot's [image: …] line. Models dress it up in many ways,
// and all of them count: in **bold**, `code` or a ![markdown image], as
// "[Image prompt: …]", spread over a few lines, or with [brackets] inside
// (a negative prompt, say). Group 1 is what's inside.
var inlineRe = regexp.MustCompile(`(?i)(?:!|[*_` + "`" + `]{1,3})?\[(?:image|img|picture|photo)(?:[ \t]+(?:prompt|description))?[ \t]*:\s*` +
	`((?:[^\[\]\n]|\n[^\[\]\n]|\[[^\[\]\n]*\]){3,})\](?:[*_` + "`" + `]{1,3})?`)

// leftoverMarkerRe catches markers too long to draw, so they don't show.
var leftoverMarkerRe = regexp.MustCompile(`(?i)\[(?:image|img|picture|photo)(?:[ \t]+(?:prompt|description))?[ \t]*:[^\]]*\]`)

// emptyFenceRe is a code block left empty once its marker is gone.
var emptyFenceRe = regexp.MustCompile("(?m)^[ \t]*```[\\w-]*[ \t]*\n(?:[ \t]*\n)*[ \t]*```[ \t]*$\n?")

// toolEchoRe is the image tool's answer, when a model repeats it.
var toolEchoRe = regexp.MustCompile(`(?i)\(?\s*seed\s*\d{1,20}\s*:\s*pass seed \d{1,20} to make another with the same look\s*\)?\.?`)

// withoutMarkers takes picture markers (and what's left of their dressing)
// out of a reply.
func withoutMarkers(text string) string {
	text = inlineRe.ReplaceAllString(text, "")
	text = leftoverMarkerRe.ReplaceAllString(text, "")
	text = pictureNoteRe.ReplaceAllString(text, "")
	text = toolEchoRe.ReplaceAllString(text, "")
	text = emptyFenceRe.ReplaceAllString(text, "")
	return strings.TrimSpace(collapseBlankLines(emptyItemRe.ReplaceAllString(text, "")))
}

// ImageRef is an image attached to a message (kept in Message.Data["images"]).
type ImageRef struct {
	ID       string `json:"id"`
	Prompt   string `json:"prompt"`
	Negative string `json:"negative_prompt,omitempty"`
	Backend  string `json:"backend"`
	Model    string `json:"model,omitempty"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Seed     int64  `json:"seed,omitempty"`
	// Settings it was made with (seed, steps, sampler, …), to make it again.
	Settings *imagegen.Options `json:"settings,omitempty"`
	// Pictures people upload: Source is "upload"; Format is jpg, png, gif or
	// webp; Name is the original file name.
	Source string `json:"source,omitempty"`
	Format string `json:"format,omitempty"`
	Name   string `json:"name,omitempty"`
	Bytes  int    `json:"bytes,omitempty"`
	// Video clips: Media is "video"; From is the picture that was animated.
	Media   string  `json:"media,omitempty"`
	Frames  int     `json:"frames,omitempty"`
	FPS     int     `json:"fps,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
	From    string  `json:"from,omitempty"`
}

const SourceUpload = "upload"

// ImagesOf returns a message's images.
func ImagesOf(m Message) []ImageRef {
	raw, ok := m.Data["images"]
	if !ok {
		return nil
	}
	b, _ := json.Marshal(raw)
	var out []ImageRef
	_ = json.Unmarshal(b, &out)
	return out
}

func imagesData(refs []ImageRef) []any {
	out := make([]any, len(refs))
	for i, r := range refs {
		out[i] = r
	}
	return out
}

// EnableImages turns on image generation, storing pictures in m.
func (s *Service) EnableImages(m *media.Store) {
	s.media = m
	media.HEICAllowed = func() bool { return s.pictureKindOn("heic") } // pictures.go
}

func (s *Service) imagesEnabled() bool { return s.media != nil }

// picturesOn: pictures can be made here, and an admin hasn't switched them off.
func (s *Service) picturesOn() bool { return s.imagesEnabled() && s.FeatureOn(FeaturePictures) }

// videosOn: the same for video clips.
func (s *Service) videosOn() bool { return s.imagesEnabled() && s.FeatureOn(FeatureVideos) }

// ---------------------------------------------------------------- generator settings

// SaveImageBackend validates and stores a generator. An empty password keeps
// the one already saved, so admins can edit settings without retyping it.
func (s *Service) SaveImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error) {
	if err := c.Validate(); err != nil {
		return imagegen.Config{}, inputErr("%v", err)
	}
	if c.Password == "" {
		if old, err := s.store.GetImageBackend(ctx, c.Name); err == nil && sameServer(old.URL, c.URL) {
			c.Password = old.Password
		}
	}
	return s.store.UpsertImageBackend(ctx, c)
}

// ProbeImageBackend checks a generator's settings and lists its models.
// With rescan, the server first looks for checkpoint files added since it
// started. An empty password means the saved one.
func (s *Service) ProbeImageBackend(ctx context.Context, c imagegen.Config, rescan bool) (imagegen.Inventory, error) {
	if err := c.Validate(); err != nil {
		return imagegen.Inventory{}, inputErr("%v", err)
	}
	if c.Password == "" {
		if old, err := s.store.GetImageBackend(ctx, c.Name); err == nil && old.URL == c.URL {
			c.Password = old.Password
		}
	}
	timeout := 20 * time.Second
	if rescan {
		timeout = 60 * time.Second // scanning a big models folder takes a while
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return imagegen.New(c).Inventory(ctx, rescan)
}

// backendFor picks a generator by name, or the first one if name is empty.
func (s *Service) backendFor(ctx context.Context, name string) (imagegen.Config, error) {
	if !s.imagesEnabled() {
		return imagegen.Config{}, inputErr("image generation is turned off on this server")
	}
	if !s.FeatureOn(FeaturePictures) {
		return imagegen.Config{}, featureOff("Making pictures")
	}
	if name != "" {
		c, err := s.store.GetImageBackend(ctx, name)
		if errors.Is(err, ErrNotFound) {
			return c, inputErr("there's no image generator called %q", name)
		}
		return c, err
	}
	all, err := s.store.ListImageBackends(ctx)
	if err != nil {
		return imagegen.Config{}, err
	}
	if len(all) == 0 {
		return imagegen.Config{}, inputErr("no image generators are set up yet; an admin can add one")
	}
	return all[0], nil
}

// render generates one picture and stores it for the conversation.
func (s *Service) render(ctx context.Context, convID string, cfg imagegen.Config, req imagegen.Request) (ImageRef, error) {
	res, err := imagegen.New(cfg).Generate(ctx, req)
	if err != nil {
		return ImageRef{}, err
	}
	id, err := s.media.SavePNG(convID, res.PNG)
	if err != nil {
		return ImageRef{}, fmt.Errorf("saving image: %w", err)
	}
	used := res.Used
	return ImageRef{ID: id, Prompt: req.Prompt, Negative: req.NegativePrompt, Backend: cfg.Name,
		Model: res.Model, Width: res.Width, Height: res.Height, Seed: res.Seed, Settings: &used}, nil
}

// ---------------------------------------------------------------- people

type ImageParams struct {
	ConversationID string      `json:"conversation_id"`
	User           Participant `json:"user"`
	Prompt         string      `json:"prompt"`
	NegativePrompt string      `json:"negative_prompt"`
	Shape          string      `json:"shape"`   // square (default), portrait, landscape
	Backend        string      `json:"backend"` // empty = first generator
	// Seed, steps, sampler and the rest; zero values use the generator's.
	imagegen.Options
	// Async returns once the request is accepted; the picture arrives as a
	// message, or a notice is posted if it fails.
	Async bool `json:"async"`
}

// Imagine generates a picture for a person and posts it to the conversation.
// With Async it returns an empty message once the work has started.
func (s *Service) Imagine(ctx context.Context, p ImageParams) (Message, error) {
	p.Prompt = strings.TrimSpace(p.Prompt)
	if p.Prompt == "" {
		return Message{}, inputErr("describe the picture you want")
	}
	if len(p.Prompt) > maxPromptLen || len(p.NegativePrompt) > maxPromptLen {
		return Message{}, inputErr("prompts must be at most %d characters", maxPromptLen)
	}
	shape, err := parseShape(p.Shape)
	if err != nil {
		return Message{}, err
	}
	if err := p.Options.Validate(); err != nil {
		return Message{}, inputErr("%v", err)
	}
	p.User.Kind = KindUser
	if err := p.User.validate(); err != nil {
		return Message{}, err
	}
	conv, err := s.store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		return Message{}, err
	}
	if err := writable(&conv); err != nil {
		return Message{}, err
	}
	cfg, err := s.backendFor(ctx, p.Backend)
	if err != nil {
		return Message{}, err
	}
	p.User = s.participantFor(ctx, p.User)
	if !conv.IsMember(KindUser, p.User.ID) {
		if conv.Kind == ConvDirect {
			return Message{}, inputErr("you're not part of this direct conversation")
		}
		if conv, err = s.AddParticipant(ctx, conv.ID, p.User, ""); err != nil {
			return Message{}, err
		}
	}
	author, _ := conv.find(KindUser, p.User.ID)
	key := "user:" + author.ID
	if !s.busy.claim(key) {
		return Message{}, inputErr("you already have a picture on the way; wait for it to finish")
	}
	req := imagegen.Request{Prompt: p.Prompt, NegativePrompt: p.NegativePrompt, Shape: shape, Options: p.Options}

	work := func(ctx context.Context) (Message, error) {
		var once sync.Once
		release := func() { once.Do(func() { s.busy.release(key) }) }
		defer release()
		s.activity(conv.ID, KindUser, author.ID, author.Label(), activityPainting, true)
		defer s.activity(conv.ID, KindUser, author.ID, author.Label(), activityPainting, false)
		ref, err := s.render(ctx, conv.ID, cfg, req)
		// Painted: the next one may start before this one is posted, so
		// someone who sees the picture and asks again isn't told to wait.
		release()
		if err != nil {
			return Message{}, err
		}
		if ctx.Err() != nil { // stopped just as it finished
			s.media.DeleteMedia(conv.ID, ref.ID)
			return Message{}, ctx.Err()
		}
		return s.append(ctx, Message{
			ConversationID: conv.ID, AuthorKind: KindUser, AuthorID: author.ID, AuthorName: author.Label(),
			Kind: MsgMessage, Content: p.Prompt,
			Data: map[string]any{"images": imagesData([]ImageRef{ref}), "caption_is_prompt": true},
		})
	}
	if !p.Async {
		return work(ctx)
	}
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.TimeoutSec+30)*time.Second)
		defer cancel()
		bg, r, done := s.track(bg, conv.ID, runPicture, author.ID)
		defer done()
		_, err := work(bg)
		if who := s.stoppedBy(r); who != "" {
			s.stopNote(conv.ID, who+" stopped "+author.Label()+"'s picture.")
			return
		}
		if err != nil {
			s.log.Printf("chat: image for %s in %s: %v", author.ID, conv.ID, err)
			s.notice(conv.ID, author.Label()+"'s picture couldn't be created: "+truncate(err.Error(), 200), "image_error")
		}
	}()
	return Message{}, nil
}

func parseShape(s string) (imagegen.Shape, error) {
	switch imagegen.Shape(s) {
	case "", imagegen.Square:
		return imagegen.Square, nil
	case imagegen.Portrait, imagegen.Landscape:
		return imagegen.Shape(s), nil
	}
	return "", inputErr("shape must be square, portrait or landscape")
}

// notice posts a system message without depending on a caller's context.
func (s *Service) notice(convID, text, kind string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.event(ctx, convID, text, map[string]any{"event": "error", "kind": kind})
}

// ---------------------------------------------------------------- bots

func (b *Bot) imageMode() string {
	if b.ImageBackend == "" {
		return ImageOff
	}
	switch b.ImageMode {
	case ImageTool, ImageInline:
		return b.ImageMode
	}
	return ImageOff
}

func (b *Bot) styled(prompt string) string {
	if st := strings.TrimSpace(b.ImageStyle); st != "" {
		return prompt + ", " + st
	}
	return prompt
}

// leftOut adds the bot's Leave out to a picture's own negative prompt (the
// generator's Always leave out is added after both).
func (b *Bot) leftOut(negative string) string {
	var parts []string
	for _, p := range []string{negative, b.ImageNegative} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

// botImages handles [image: ...] markers in an inline-mode bot's reply: it
// strips them from the text and generates the pictures.
func (s *Service) botImages(ctx context.Context, conv *Conversation, b Bot, text string) (string, []ImageRef) {
	matches := inlineRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	clean := withoutMarkers(text)
	if !s.FeatureOn(FeaturePictures) {
		return clean, nil // switched off by an admin: drop the markers quietly
	}
	cfg, err := s.backendFor(ctx, b.ImageBackend)
	if err != nil {
		s.notice(conv.ID, b.Label()+" tried to share a picture, but "+err.Error(), "image_error")
		return clean, nil
	}
	var refs []ImageRef
	if limit := b.imageMax(); len(matches) > limit {
		s.notice(conv.ID, fmt.Sprintf("%s described %d pictures; the first %d were made. (A bot can share up to %d per reply; change it under Pictures in the bot's settings.)",
			b.Label(), len(matches), limit, limit), "image_limit")
		matches = matches[:limit]
	}
	for _, m := range matches {
		if ctx.Err() != nil {
			break
		}
		desc, req := s.markerRequest(ctx, conv.ID, b, m[1])
		if ref, err := s.botRender(ctx, conv.ID, b, cfg, req); err != nil {
			if ctx.Err() != nil {
				break
			}
			s.notice(conv.ID, b.Label()+"'s picture couldn't be created: "+truncate(err.Error(), 200), "image_error")
		} else {
			ref.Prompt = desc // show the bot's description, without the style suffix or settings
			refs = append(refs, ref)
		}
	}
	if s.FeatureOn(FeaturePictureMarkers) {
		return text, refs // troubleshooting: keep the lines
	}
	return clean, refs
}

// pictureNoteRe matches how earlier pictures are shown to bots, in case one
// copies it into a reply.
var pictureNoteRe = regexp.MustCompile(`(?i)\((?:picture|image)\s*:\s*(?:[^()\n]|\([^()\n]*\)){3,1000}?(?:,\s*seed\s*\d+)?\)`)

// stripPictureMarkers removes [image: …] lines and copied "(picture: …)"
// notes from a reply that isn't making pictures from them, unless an admin
// asked to see them.
func (s *Service) stripPictureMarkers(text string) string {
	if s.FeatureOn(FeaturePictureMarkers) {
		return text
	}
	if !inlineRe.MatchString(text) && !leftoverMarkerRe.MatchString(text) && !pictureNoteRe.MatchString(text) && !toolEchoRe.MatchString(text) {
		return text
	}
	return withoutMarkers(text)
}

func (s *Service) botRender(ctx context.Context, convID string, b Bot, cfg imagegen.Config, req imagegen.Request) (ImageRef, error) {
	req.NegativePrompt = b.leftOut(req.NegativePrompt) // every bot picture, however it was asked for
	key := "bot:" + b.Name + ":" + convID
	if !s.busy.claim(key) {
		return ImageRef{}, errors.New("already creating a picture here")
	}
	defer s.busy.release(key)
	s.activity(convID, KindBot, b.Name, b.Label(), activityPainting, true)
	defer s.activity(convID, KindBot, b.Name, b.Label(), activityThinking, true)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSec)*time.Second)
	defer cancel()
	return s.render(ctx, convID, cfg, req)
}

func collapseBlankLines(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

// imageTool is the generate_image tool for tool-mode bots. The picture is
// posted to the conversation as soon as it's ready.
type imageTool struct {
	svc  *Service
	bot  Bot
	conv string
}

func (t *imageTool) Name() string { return imageToolName }
func (t *imageTool) Description() string {
	d := "Create a picture from a text description and show it to everyone in this conversation."
	if t.bot.Appearance != "" {
		d += " When you appear in the picture, describe yourself as: " + t.bot.Appearance
	}
	return d
}
func (t *imageTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prompt":             map[string]any{"type": "string", "description": "Detailed visual description of the picture"},
			"negative_prompt":    map[string]any{"type": "string", "description": "Things to keep out of the picture"},
			"shape":              map[string]any{"type": "string", "enum": []string{"square", "portrait", "landscape"}},
			"seed":               map[string]any{"type": "integer", "description": "Reuse an earlier picture's seed (shown as [image: … | seed=N]) to keep its look and composition; leave out for a new random one"},
			"use_last_seed":      map[string]any{"type": "boolean", "description": "Use the seed of the latest picture in this conversation"},
			"variation_strength": map[string]any{"type": "number", "description": "With a seed: 0.1 = nearly the same picture, 0.6 = quite different"},
			"steps":              map[string]any{"type": "integer", "description": "Sampling steps (more = more detail, slower); leave out for the default"},
			"cfg_scale":          map[string]any{"type": "number", "description": "How closely to follow the prompt (about 4-10); leave out for the default"},
			"sampler":            map[string]any{"type": "string", "description": "Sampler name, e.g. Euler a or DPM++ 2M; leave out for the default"},
			"scheduler":          map[string]any{"type": "string", "description": "Scheduler, e.g. Karras; leave out for the default"},
		},
		"required": []string{"prompt"},
	}
}
func (t *imageTool) Run(ctx context.Context, args []string) (tools.Result, error) {
	raw, _ := json.Marshal(map[string]string{"prompt": strings.Join(args, " ")})
	return t.RunJSON(ctx, raw)
}
func (t *imageTool) RunJSON(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var a struct {
		Prompt         string `json:"prompt"`
		NegativePrompt string `json:"negative_prompt"`
		Shape          string `json:"shape"`
		UseLastSeed    bool   `json:"use_last_seed"`
		imagegen.Options
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return tools.Result{}, fmt.Errorf("invalid arguments: %v", err)
	}
	a.Prompt = strings.TrimSpace(a.Prompt)
	if a.Prompt == "" || len(a.Prompt) > maxPromptLen {
		return tools.Result{}, errors.New("prompt must be 1-1000 characters")
	}
	shape, err := parseShape(a.Shape)
	if err != nil {
		shape = imagegen.Square
	}
	cfg, err := t.svc.backendFor(ctx, t.bot.ImageBackend)
	if err != nil {
		return tools.Result{}, err
	}
	opts := a.Options
	opts.Width, opts.Height = 0, 0 // shapes only
	if a.UseLastSeed {
		if last := t.svc.lastSeed(ctx, t.conv, t.bot.Name); last > 0 {
			opts.Seed = last
		}
	}
	if err := opts.Validate(); err != nil {
		return tools.Result{}, err
	}
	ref, err := t.svc.botRender(ctx, t.conv, t.bot, cfg, imagegen.Request{Prompt: t.bot.styled(a.Prompt), NegativePrompt: a.NegativePrompt, Shape: shape, Options: opts})
	if err != nil {
		return tools.Result{}, err
	}
	ref.Prompt = a.Prompt
	if _, err := t.svc.append(ctx, Message{
		ConversationID: t.conv, AuthorKind: KindBot, AuthorID: t.bot.Name, AuthorName: t.bot.Label(),
		Kind: MsgMessage, Content: "", Data: map[string]any{"images": imagesData([]ImageRef{ref})},
	}); err != nil {
		return tools.Result{}, err
	}
	return tools.Result{Output: fmt.Sprintf("The picture is now showing in the conversation (seed %d: pass seed %d to make another with the same look). "+
		"Comment on it briefly if you like; don't repeat the prompt or post a link.", ref.Seed, ref.Seed)}, nil
}

// contextText is how a message reads to a bot: its text plus [image: ...]
// for each picture, so bots know what was shown.
func contextText(m Message) string { return contextTextWith(m, nil) }

// contextTextWith shows shared photos with their descriptions, when known.
func contextTextWith(m Message, desc map[string]string) string {
	if note := projectNote(m); note != "" {
		if t := strings.TrimSpace(m.Content); t != "" {
			return t + "\n" + note
		}
		return note
	}
	refs := ImagesOf(m)
	if len(refs) == 0 {
		return m.Content
	}
	parts := []string{}
	if t := strings.TrimSpace(m.Content); t != "" && !(m.Data["caption_is_prompt"] == true && len(refs) == 1 && t == refs[0].Prompt) {
		parts = append(parts, t)
	}
	for _, r := range refs {
		if r.Source == SourceUpload {
			if d := desc[r.ID]; d != "" {
				parts = append(parts, d) // photoNote (pictures.go): its description and text, or that it's for local models only
			} else {
				parts = append(parts, "[shared a photo]")
			}
			continue
		}
		if r.IsVideo() {
			parts = append(parts, "[video: "+r.Prompt+"]")
			continue
		}
		// Not in the [image: …] form bots write, so they don't copy it into
		// replies; the seed lets them make another with the same look.
		if r.Seed > 0 {
			parts = append(parts, fmt.Sprintf("(picture: %s, seed %d)", r.Prompt, r.Seed))
		} else {
			parts = append(parts, "(picture: "+r.Prompt+")")
		}
	}
	return strings.Join(parts, "\n")
}

// markerRequest reads "[image: description | seed=123 | variation=0.3]":
// the description, and any settings after "|" (seed may be "last").
func (s *Service) markerRequest(ctx context.Context, convID string, b Bot, inner string) (string, imagegen.Request) {
	parts := strings.Split(strings.Join(strings.Fields(inner), " "), "|")
	desc := strings.TrimSpace(parts[0])
	if len(desc) > maxPromptLen { // drawn from the start of a very long one
		desc = strings.ToValidUTF8(desc[:maxPromptLen], "")
	}
	// "(seed 123)" at the end, as some models write it
	if m := seedTailRe.FindStringSubmatch(desc); m != nil {
		desc = strings.TrimSpace(desc[:len(desc)-len(m[0])])
		parts = append(parts, "seed="+m[1])
	}
	req := imagegen.Request{Shape: imagegen.Square}
	var o imagegen.Options
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if !ok {
			k, v, ok = strings.Cut(strings.TrimSpace(p), ":")
		}
		if !ok {
			if f := strings.Fields(p); len(f) == 2 {
				k, v = f[0], f[1]
			}
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "seed":
			switch strings.ToLower(v) {
			case "last", "same", "previous", "prev":
				o.Seed = s.lastSeed(ctx, convID, b.Name)
			default:
				o.Seed, _ = strconv.ParseInt(v, 10, 64)
			}
		case "variation", "variation_strength", "vary":
			o.VariationStrength, _ = strconv.ParseFloat(v, 64)
		case "steps":
			o.Steps, _ = strconv.Atoi(v)
		case "cfg", "cfg_scale", "guidance":
			o.CFGScale, _ = strconv.ParseFloat(v, 64)
		case "sampler":
			o.Sampler = v
		case "scheduler":
			o.Scheduler = v
		case "shape":
			if sh, err := parseShape(strings.ToLower(v)); err == nil {
				req.Shape = sh
			}
		}
	}
	if o.Validate() != nil {
		o = imagegen.Options{Seed: max(o.Seed, 0)} // keep the seed at least
		if o.Validate() != nil {
			o = imagegen.Options{}
		}
	}
	req.Prompt, req.Options = b.styled(desc), o
	return desc, req
}

var seedTailRe = regexp.MustCompile(`(?i)\(\s*seed\s*[:=]?\s*(\d{1,16})\s*\)$`)

// lastSeed is the seed of the latest made picture in a conversation (this
// bot's if it has one), for "seed=last".
func (s *Service) lastSeed(ctx context.Context, convID, bot string) int64 {
	msgs, err := s.store.ListMessages(ctx, convID, MessageQuery{Limit: 200})
	if err != nil {
		return 0
	}
	var any int64
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, r := range ImagesOf(msgs[i]) {
			if r.Seed <= 0 || r.Source == SourceUpload || r.IsVideo() {
				continue
			}
			if msgs[i].AuthorKind == KindBot && msgs[i].AuthorID == bot {
				return r.Seed
			}
			if any == 0 {
				any = r.Seed
			}
		}
	}
	return any
}

// ---------------------------------------------------------------- busy guard

// busySet allows one picture at a time per person (or per bot per conversation).
type busySet struct {
	mu sync.Mutex
	m  map[string]bool
}

func (b *busySet) claim(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m[key] {
		return false
	}
	b.m[key] = true
	return true
}

func (b *busySet) release(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.m, key)
}

// SharedImage is one picture posted in a conversation, with who posted it.
type SharedImage struct {
	MessageID  string    `json:"message_id"`
	Seq        int64     `json:"seq"`
	AuthorKind string    `json:"author_kind"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author_name"`
	CreatedAt  time.Time `json:"created_at"`
	Caption    string    `json:"caption,omitempty"` // the message's text
	Image      ImageRef  `json:"image"`
}

// maxSlideshowScan bounds how far back ConversationImages looks.
const maxSlideshowScan = 50000

// ConversationImages lists every picture in a conversation, oldest first.
func (s *Service) ConversationImages(ctx context.Context, convID string) ([]SharedImage, error) {
	if _, err := s.store.GetConversation(ctx, convID); err != nil {
		return nil, err
	}
	var out []SharedImage
	before, scanned := int64(0), 0
	for scanned < maxSlideshowScan {
		page, err := s.store.ListMessages(ctx, convID, MessageQuery{BeforeSeq: before, Limit: 1000, IncludeTools: true})
		if err != nil {
			return nil, err
		}
		for i := len(page) - 1; i >= 0; i-- { // newest first, reversed at the end
			m := page[i]
			imgs := ImagesOf(m)
			for j := len(imgs) - 1; j >= 0; j-- {
				out = append(out, SharedImage{MessageID: m.ID, Seq: m.Seq, AuthorKind: m.AuthorKind, AuthorID: m.AuthorID,
					AuthorName: m.AuthorName, CreatedAt: m.CreatedAt, Caption: m.Content, Image: imgs[j]})
			}
		}
		scanned += len(page)
		if len(page) < 1000 {
			break
		}
		before = page[0].Seq
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

type invCache struct {
	at  time.Time
	inv imagegen.Inventory
}

var imageInventories sync.Map // generator name -> invCache

// ImageOptions lists a generator's samplers, schedulers, LoRAs and
// embeddings (kept a minute).
func (s *Service) ImageOptions(ctx context.Context, name string) (imagegen.Inventory, error) {
	cfg, err := s.backendFor(ctx, name)
	if err != nil {
		return imagegen.Inventory{}, err
	}
	key := cfg.Name + "|" + cfg.UpdatedAt.String()
	if c, ok := imageInventories.Load(key); ok && time.Since(c.(invCache).at) < time.Minute {
		return c.(invCache).inv, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	inv, err := imagegen.New(cfg).Inventory(ctx, false)
	if err != nil {
		return inv, err
	}
	imageInventories.Store(key, invCache{at: time.Now(), inv: inv})
	return inv, nil
}
