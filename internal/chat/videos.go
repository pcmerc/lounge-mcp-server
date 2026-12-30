package chat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/ids"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/llm"
	"mcpserver/internal/videogen"
)

// Video clips. Making one takes minutes, so every clip is a background job:
// the conversation shows "is making a video…" (or "is waiting for the video
// machine…" while ComfyUI is busy with other clips), and the clip arrives as
// its own message. Clips are stored with the conversation's pictures and
// listed in Message.Data["images"] with Media "video".
const (
	VideoOff      = "off"
	VideoRequests = "requests" // when someone asks for a video
	VideoInline   = "inline"   // also when the bot writes [video: ...] itself

	MediaVideo    = "video"
	SourceAnimate = "animate" // a person animated a picture

	activityFilming = "filming"
	activityQueued  = "filming_queued"

	maxVideoJobs      = 6 // per generator, running and waiting
	defaultMotion     = "natural, gentle motion; the scene comes to life, smooth camera"
	videoPromptWriter = "You write prompts for an AI video generator that makes clips a few seconds long, without sound."
	videoInstructions = "You can also share a short video clip (a few seconds, no sound). Only when someone asks for a video or clip, " +
		"or when moving pictures would clearly be better than a still, put [video: what happens in the clip] on its own line: " +
		"who or what is shown, what moves and how, the setting, lighting and camera movement. At most one per reply. " +
		"It takes a few minutes to make, and it will appear by itself."
	videoRequestNote = "When someone asks you for a video or clip, a short silent clip matching your reply is made for you " +
		"and posted a few minutes after it. So go along with it in your reply; never say you can't send videos."
)

var (
	videoMarkerRe = regexp.MustCompile(`(?i)\[(?:video|clip|movie|animation)\s*:\s*([^\]\n]{3,` + fmt.Sprint(maxPromptLen) + `})\]`)
	// videoRequestRe spots someone asking for a clip: "send me a video of…",
	// "make a short clip", "can I see a video?", "animate this picture".
	videoRequestRe = regexp.MustCompile(`(?i)` +
		`\b(?:send|show|share|make|create|generate|record|film|shoot|post|give|take|do)\b[^.?!\n]{0,40}?\b(?:videos?|vids?|clips?|movies?|animations?|footage|reels?)\b` +
		`|\b(?:can|could|may) (?:i|we) see (?:a |an |the )?(?:short )?(?:videos?|vids?|clips?)\b` +
		`|\b(?:videos?|vids?|clips?) (?:of|please|pls)\b` +
		`|\banimate (?:this|that|it|the|your|my|our|her|his|their)\b`)
)

// AskedForVideo reports whether a message asks for a video clip.
func AskedForVideo(text string) bool { return videoRequestRe.MatchString(text) }

func (b *Bot) videoMode() string {
	if b.VideoBackend == "" {
		return VideoOff
	}
	switch b.VideoMode {
	case VideoRequests, VideoInline:
		return b.VideoMode
	}
	return VideoOff
}

func (b *Bot) videoStyled(prompt string) string {
	if st := strings.TrimSpace(b.VideoStyle); st != "" {
		return prompt + ", " + st
	}
	return prompt
}

// IsVideo reports whether an image ref is a video clip.
func (r ImageRef) IsVideo() bool { return r.Media == MediaVideo }

// ---------------------------------------------------------------- generator settings

// SaveVideoBackend validates and stores a video generator. An empty password
// or API key keeps the one already saved.
func (s *Service) SaveVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error) {
	if err := c.Validate(); err != nil {
		return videogen.Config{}, inputErr("%v", err)
	}
	s.keepVideoSecrets(ctx, &c)
	return s.store.UpsertVideoBackend(ctx, c)
}

func (s *Service) keepVideoSecrets(ctx context.Context, c *videogen.Config) {
	if old, err := s.store.GetVideoBackend(ctx, c.Name); err == nil && sameServer(old.URL, c.URL) {
		if c.Password == "" && c.Username == old.Username {
			c.Password = old.Password
		}
		if c.APIKey == "" {
			c.APIKey = old.APIKey
		}
	}
}

// ProbeVideoBackend checks a video generator's settings: the server, the
// nodes its workflow needs, and the model files.
func (s *Service) ProbeVideoBackend(ctx context.Context, c videogen.Config) (videogen.ProbeResult, error) {
	if err := c.Validate(); err != nil {
		return videogen.ProbeResult{}, inputErr("%v", err)
	}
	s.keepVideoSecrets(ctx, &c)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return videogen.New(c).Probe(ctx)
}

// VideoModels lists the model files on a video generator's ComfyUI
// machine, by kind, for the admin screen's drop-downs. Only the address and
// credentials need to be filled in.
func (s *Service) VideoModels(ctx context.Context, c videogen.Config) (map[string][]string, error) {
	probe := videogen.Config{Name: c.Name, Kind: c.Kind, URL: c.URL, Username: c.Username, Password: c.Password, APIKey: c.APIKey}
	if probe.Name == "" {
		probe.Name = "new"
	}
	if err := probe.Validate(); err != nil {
		return nil, inputErr("%v", err)
	}
	s.keepVideoSecrets(ctx, &probe)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return videogen.New(probe).ListModels(ctx)
}

// FreeVideoBackend unloads the models on a video generator's machine.
func (s *Service) FreeVideoBackend(ctx context.Context, name string) error {
	c, err := s.store.GetVideoBackend(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return inputErr("there's no video generator called %q", name)
	} else if err != nil {
		return err
	}
	return videogen.New(c).Free(ctx)
}

// videoBackendFor picks a generator by name, or the first one.
func (s *Service) videoBackendFor(ctx context.Context, name string) (videogen.Config, error) {
	if !s.imagesEnabled() {
		return videogen.Config{}, inputErr("videos are turned off on this server")
	}
	if !s.FeatureOn(FeatureVideos) {
		return videogen.Config{}, featureOff("Making videos")
	}
	if name != "" {
		c, err := s.store.GetVideoBackend(ctx, name)
		if errors.Is(err, ErrNotFound) {
			return c, inputErr("there's no video generator called %q", name)
		}
		return c, err
	}
	all, err := s.store.ListVideoBackends(ctx)
	if err != nil {
		return videogen.Config{}, err
	}
	if len(all) == 0 {
		return videogen.Config{}, inputErr("no video generators are set up yet; an admin can add one")
	}
	return all[0], nil
}

// ---------------------------------------------------------------- jobs

// VideoJob is a clip being made.
type VideoJob struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	AuthorKind     string    `json:"author_kind"`
	AuthorID       string    `json:"author_id"`
	AuthorName     string    `json:"author_name"`
	Prompt         string    `json:"prompt"`
	Backend        string    `json:"backend"`
	Animating      bool      `json:"animating,omitempty"`
	State          string    `json:"state"` // starting, queued, running
	Ahead          int       `json:"ahead,omitempty"`
	StartedAt      time.Time `json:"started_at"`

	cancel   context.CancelFunc
	canceled bool
}

type videoJobs struct {
	mu   sync.Mutex
	jobs map[string]*VideoJob
}

func (s *Service) jobs() *videoJobs {
	s.videoOnce.Do(func() { s.videoJobs = &videoJobs{jobs: map[string]*VideoJob{}} })
	return s.videoJobs
}

// VideoJobs lists the clips being made in a conversation.
func (s *Service) VideoJobs(convID string) []VideoJob {
	j := s.jobs()
	j.mu.Lock()
	defer j.mu.Unlock()
	out := []VideoJob{}
	for _, v := range j.jobs {
		if v.ConversationID == convID {
			out = append(out, *v)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].StartedAt.Before(out[b].StartedAt) })
	return out
}

// CancelVideo stops a clip. People can stop their own; admins (by) can stop any.
func (s *Service) CancelVideo(convID, jobID, userID string, admin bool) error {
	j := s.jobs()
	j.mu.Lock()
	defer j.mu.Unlock()
	v, ok := j.jobs[jobID]
	if !ok || v.ConversationID != convID {
		return inputErr("that video is already finished")
	}
	if !admin && !(v.AuthorKind == KindUser && v.AuthorID == userID) {
		return inputErr("only %s or an admin can stop this video", v.AuthorName)
	}
	v.canceled = true
	v.cancel()
	return nil
}

// videoTask is one clip to make in the background.
type videoTask struct {
	conv                             string
	authorKind, authorID, authorName string
	cfg                              videogen.Config
	shape                            videogen.Shape
	seconds                          float64 // 0 = the generator's usual length
	prompt                           string  // what to show people
	negative                         string
	from                             string // picture id to animate
	busyKey                          string
	// writePrompt, if set, works out the prompt first (bots use their model).
	writePrompt func(ctx context.Context) (shown, sent string, ok bool)
	// still, if set, paints the first frame first (bots with VideoStill).
	still func(ctx context.Context, prompt string) (ImageRef, error)
	data  map[string]any // extra message data
}

// startVideo registers a job and makes the clip in the background.
func (s *Service) startVideo(t videoTask) (VideoJob, error) {
	j := s.jobs()
	j.mu.Lock()
	n := 0
	for _, v := range j.jobs {
		if v.Backend == t.cfg.Name {
			n++
		}
	}
	if n >= maxVideoJobs {
		j.mu.Unlock()
		return VideoJob{}, inputErr("%d videos are already being made on %s; try again in a few minutes", n, t.cfg.Name)
	}
	if !s.busy.claim(t.busyKey) {
		j.mu.Unlock()
		if t.authorKind == KindBot {
			return VideoJob{}, errors.New("already making a video here")
		}
		return VideoJob{}, inputErr("you already have a video on the way; wait for it to finish")
	}
	// A longer clip than usual gets proportionally longer to finish.
	limit := float64(t.cfg.TimeoutSec)
	if t.seconds > t.cfg.Seconds && t.cfg.Seconds > 0 {
		limit *= t.seconds / t.cfg.Seconds
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limit+120)*time.Second)
	job := &VideoJob{ID: ids.New(), ConversationID: t.conv, AuthorKind: t.authorKind, AuthorID: t.authorID, AuthorName: t.authorName,
		Prompt: t.prompt, Backend: t.cfg.Name, Animating: t.from != "", State: "starting", StartedAt: time.Now().UTC(), cancel: cancel}
	j.jobs[job.ID] = job
	snapshot := *job
	j.mu.Unlock()

	go func() {
		defer cancel()
		released := false
		release := func() {
			if !released {
				released = true
				s.busy.release(t.busyKey)
			}
		}
		defer release()
		s.activity(t.conv, t.authorKind, t.authorID, t.authorName, activityFilming, true)
		ref, err := s.makeVideo(ctx, job, t)
		j.mu.Lock()
		canceled := job.canceled
		delete(j.jobs, job.ID) // before the event, so a page refreshing its job list doesn't see it
		j.mu.Unlock()
		if canceled || err != nil {
			release() // free before the notice, so asking again right after it works
		}
		s.activity(t.conv, t.authorKind, t.authorID, t.authorName, activityFilming, false)
		switch {
		case canceled:
			s.stopNote(t.conv, t.authorName+"'s video was stopped.")
		case errors.Is(err, errNoVideo):
		case err != nil:
			s.log.Printf("chat: video for %s %s in %s: %v", t.authorKind, t.authorID, t.conv, err)
			s.notice(t.conv, t.authorName+"'s video couldn't be made: "+truncate(err.Error(), 300), "video_error")
		default:
			data := map[string]any{"images": imagesData([]ImageRef{ref})}
			for k, v := range t.data {
				data[k] = v
			}
			content := ""
			if t.authorKind == KindUser {
				content, data["caption_is_prompt"] = ref.Prompt, true
			}
			post, done := context.WithTimeout(context.Background(), 15*time.Second)
			defer done()
			if _, err := s.append(post, Message{ConversationID: t.conv, AuthorKind: t.authorKind, AuthorID: t.authorID,
				AuthorName: t.authorName, Kind: MsgMessage, Content: content, Data: data}); err != nil {
				s.log.Printf("chat: posting video: %v", err)
			}
		}
	}()
	return snapshot, nil
}

var errNoVideo = errors.New("no video after all")

func (s *Service) setJobState(job *VideoJob, state string, ahead int) {
	j := s.jobs()
	j.mu.Lock()
	job.State, job.Ahead = state, ahead
	j.mu.Unlock()
	what := activityFilming
	if state == "queued" {
		what = activityQueued
	}
	s.activity(job.ConversationID, job.AuthorKind, job.AuthorID, job.AuthorName, what, true)
}

func (s *Service) makeVideo(ctx context.Context, job *VideoJob, t videoTask) (ImageRef, error) {
	shown, sent := t.prompt, t.prompt
	if t.writePrompt != nil {
		var ok bool
		if shown, sent, ok = t.writePrompt(ctx); !ok {
			return ImageRef{}, errNoVideo
		}
		j := s.jobs()
		j.mu.Lock()
		job.Prompt = shown
		j.mu.Unlock()
	}
	req := videogen.Request{Prompt: sent, NegativePrompt: t.negative, Shape: t.shape, Seconds: t.seconds,
		Progress: func(state string, ahead int) { s.setJobState(job, state, ahead) }}
	from := t.from
	if t.still != nil {
		still, err := t.still(ctx, shown)
		if err != nil {
			return ImageRef{}, fmt.Errorf("painting the first frame: %w", err)
		}
		from = still.ID
	}
	if from != "" {
		img, w, h, err := s.media.ReadPicture(t.conv, from)
		if err != nil {
			return ImageRef{}, inputErr("that picture is gone")
		}
		req.Image, req.ImageWidth, req.ImageHt = img, w, h
	}
	res, err := videogen.New(t.cfg).Generate(ctx, req)
	if err != nil {
		return ImageRef{}, err
	}
	id, err := s.media.SaveClip(t.conv, res.Data, res.Ext)
	if err != nil {
		return ImageRef{}, fmt.Errorf("saving the video: %w", err)
	}
	ref := ImageRef{ID: id, Media: MediaVideo, Prompt: shown, Negative: t.negative, Backend: t.cfg.Name, Model: res.Model,
		Width: res.Width, Height: res.Height, Seed: res.Seed, Format: res.Ext, Bytes: len(res.Data),
		Frames: res.Frames, FPS: res.FPS, From: from}
	if res.FPS > 0 {
		ref.Seconds = float64(int(float64(res.Frames)/float64(res.FPS)*10+0.5)) / 10
	}
	if t.from != "" {
		ref.Source = SourceAnimate
	}
	return ref, nil
}

// ---------------------------------------------------------------- people

type VideoParams struct {
	ConversationID string      `json:"conversation_id"`
	User           Participant `json:"user"`
	Prompt         string      `json:"prompt"`
	NegativePrompt string      `json:"negative_prompt"`
	Shape          string      `json:"shape"`      // landscape (default), portrait, square
	Backend        string      `json:"backend"`    // empty = first generator
	FromImage      string      `json:"from_image"` // a picture in this conversation to animate
	// Seconds is how long the clip should last; 0 = what the prompt says
	// ("a 10 second video of…"), else the generator's usual length.
	Seconds float64 `json:"seconds,omitempty"`
}

// MakeVideo starts a clip for a person. It returns once the job is queued;
// the clip arrives as a message, or a notice explains why it failed.
func (s *Service) MakeVideo(ctx context.Context, p VideoParams) (VideoJob, error) {
	p.Prompt = strings.TrimSpace(p.Prompt)
	if p.Prompt == "" && p.FromImage == "" {
		return VideoJob{}, inputErr("describe the video you want")
	}
	if len(p.Prompt) > maxPromptLen || len(p.NegativePrompt) > maxPromptLen {
		return VideoJob{}, inputErr("prompts must be at most %d characters", maxPromptLen)
	}
	shape, err := parseVideoShape(p.Shape)
	if err != nil {
		return VideoJob{}, err
	}
	p.User.Kind = KindUser
	if err := p.User.validate(); err != nil {
		return VideoJob{}, err
	}
	conv, err := s.store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		return VideoJob{}, err
	}
	if err := writable(&conv); err != nil {
		return VideoJob{}, err
	}
	cfg, err := s.videoBackendFor(ctx, p.Backend)
	if err != nil {
		return VideoJob{}, err
	}
	if p.Seconds < 0 || p.Seconds > cfg.MaxLength() {
		return VideoJob{}, inputErr("%s makes clips of up to %g seconds", cfg.Name, cfg.MaxLength())
	}
	if p.Seconds == 0 {
		p.Seconds = secondsIn(p.Prompt)
	}
	if p.FromImage != "" {
		if !cfg.CanAnimate() {
			return VideoJob{}, inputErr("the video generator %s can't animate pictures", cfg.Name)
		}
		if _, _, _, err := s.media.ReadPicture(conv.ID, p.FromImage); err != nil {
			return VideoJob{}, inputErr("that picture can't be animated: %v", err)
		}
		if p.Prompt == "" {
			p.Prompt = defaultMotion
		}
	} else if !cfg.CanImagine() {
		return VideoJob{}, inputErr("the video generator %s only animates pictures; choose Animate on a picture", cfg.Name)
	}
	p.User = s.participantFor(ctx, p.User)
	if !conv.IsMember(KindUser, p.User.ID) {
		if conv.Kind == ConvDirect {
			return VideoJob{}, inputErr("you're not part of this direct conversation")
		}
		if conv, err = s.AddParticipant(ctx, conv.ID, p.User, ""); err != nil {
			return VideoJob{}, err
		}
	}
	author, _ := conv.find(KindUser, p.User.ID)
	return s.startVideo(videoTask{conv: conv.ID, authorKind: KindUser, authorID: author.ID, authorName: author.Label(),
		cfg: cfg, shape: shape, seconds: cfg.Length(p.Seconds), prompt: p.Prompt, negative: p.NegativePrompt, from: p.FromImage, busyKey: "video:user:" + author.ID})
}

func parseVideoShape(s string) (videogen.Shape, error) {
	switch videogen.Shape(s) {
	case "", videogen.Landscape:
		return videogen.Landscape, nil
	case videogen.Portrait, videogen.Square:
		return videogen.Shape(s), nil
	}
	return "", inputErr("shape must be landscape, portrait or square")
}

// clipLengthRe finds a length in words: "10 second", "8-sec", "12s",
// "half a minute", "1 minute".
var clipLengthRe = regexp.MustCompile(`(?i)\b(\d{1,2}(?:\.\d)?|a|one|two|three|four|five|six|seven|eight|nine|ten|twelve|fifteen|twenty|half a)[\s-]*(seconds?|secs?|s|minutes?|mins?)\b`)

var numberWords = map[string]float64{"a": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8,
	"nine": 9, "ten": 10, "twelve": 12, "fifteen": 15, "twenty": 20, "half a": 0.5}

// secondsIn is the clip length a request asks for in words (0 = none).
func secondsIn(text string) float64 {
	m := clipLengthRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, ok := numberWords[strings.ToLower(m[1])]
	if !ok {
		n, _ = strconv.ParseFloat(m[1], 64)
	}
	unit := strings.ToLower(m[2])
	if strings.HasPrefix(unit, "m") {
		if m[1] == "a" || m[1] == "one" {
			return 0 // "a minute", "one min": too vague (and too long) to be a length
		}
		n *= 60
	} else if unit == "s" && numberWords[strings.ToLower(m[1])] != 0 {
		return 0 // "two s": not a length
	}
	return n
}

// videoShapeFor picks an orientation from a prompt's wording.
func videoShapeFor(prompt string) videogen.Shape {
	p := strings.ToLower(prompt)
	for _, w := range []string{"selfie", "portrait", "full body", "full-body", "vertical", "standing"} {
		if strings.Contains(p, w) {
			return videogen.Portrait
		}
	}
	return videogen.Landscape
}

// ---------------------------------------------------------------- bots

// botVideoMarkers takes [video: ...] out of an inline-mode bot's reply and
// returns the first description.
func botVideoMarkers(b Bot, text string) (string, string) {
	if b.videoMode() != VideoInline {
		return text, ""
	}
	m := videoMarkerRe.FindStringSubmatch(text)
	if m == nil {
		return text, ""
	}
	clean := strings.TrimSpace(collapseBlankLines(emptyItemRe.ReplaceAllString(videoMarkerRe.ReplaceAllString(text, ""), "")))
	return clean, strings.TrimSpace(m[1])
}

// lastAsker is the latest message from someone other than the bot.
func lastAsker(history []Message, b Bot) *Message {
	for i := len(history) - 1; i >= 0; i-- {
		if m := history[i]; !(m.AuthorKind == KindBot && m.AuthorID == b.Name) && m.Kind == MsgMessage {
			return &history[i]
		}
	}
	return nil
}

// wantsVideo reports whether a bot should make a clip after this turn.
func (s *Service) wantsVideo(b Bot, history []Message) bool {
	if b.videoMode() == VideoOff || !s.videosOn() {
		return false
	}
	a := lastAsker(history, b)
	return a != nil && AskedForVideo(a.Content)
}

// botVideo starts a clip for a bot after its reply: from the bot's own
// [video: ...] marker, or, when someone asked for one, from a prompt the
// bot's model writes.
func (s *Service) botVideo(ctx context.Context, conv *Conversation, b Bot, cm llm.ChatModel, history []Message, reply Message, marker string) {
	cfg, err := s.videoBackendFor(ctx, b.VideoBackend)
	if err != nil {
		s.notice(conv.ID, b.Label()+" wanted to share a video, but "+err.Error(), "video_error")
		return
	}
	t := videoTask{conv: conv.ID, authorKind: KindBot, authorID: b.Name, authorName: b.Label(), cfg: cfg,
		busyKey: "video:bot:" + b.Name + ":" + conv.ID, data: map[string]any{"auto": marker == ""}}
	asker := lastAsker(history, b)
	if marker != "" {
		t.prompt = marker
		t.writePrompt = func(context.Context) (string, string, bool) { return marker, b.videoStyled(marker), true }
	} else {
		t.writePrompt = func(ctx context.Context) (string, string, bool) {
			p := s.writeVideoPrompt(ctx, b, cm, history, reply, asker)
			return p, b.videoStyled(p), p != ""
		}
	}
	if b.VideoStill && b.ImageBackend != "" && cfg.CanAnimate() {
		t.still = func(ctx context.Context, prompt string) (ImageRef, error) {
			ic, err := s.backendFor(ctx, b.ImageBackend)
			if err != nil {
				return ImageRef{}, err
			}
			shape := imagegen.Landscape
			if videoShapeFor(prompt) == videogen.Portrait {
				shape = imagegen.Portrait
			}
			ctx, cancel := context.WithTimeout(ctx, time.Duration(ic.TimeoutSec)*time.Second)
			defer cancel()
			return s.render(ctx, conv.ID, ic, imagegen.Request{Prompt: b.styled(prompt), NegativePrompt: b.leftOut(""), Shape: shape})
		}
	} else if !cfg.CanImagine() {
		s.notice(conv.ID, b.Label()+" wanted to share a video, but "+cfg.Name+" only animates pictures (turn on \"Paint a still first\" for the bot)", "video_error")
		return
	}
	if marker != "" {
		t.shape = videoShapeFor(marker)
	} else {
		t.shape = videogen.Landscape
	}
	// "send me a 10 second video": the length asked for, if any.
	if asker != nil {
		t.seconds = secondsIn(asker.Content)
	}
	if t.seconds == 0 {
		t.seconds = secondsIn(marker)
	}
	t.seconds = cfg.Length(t.seconds)
	if _, err := s.startVideo(t); err != nil && !strings.Contains(err.Error(), "already making") {
		s.notice(conv.ID, b.Label()+" wanted to share a video, but "+err.Error(), "video_error")
	}
}

// writeVideoPrompt asks the bot's model to describe the clip it sends back.
func (s *Service) writeVideoPrompt(ctx context.Context, b Bot, cm llm.ChatModel, history []Message, reply Message, asker *Message) string {
	var t strings.Builder
	start := max(0, len(history)-8)
	for _, m := range append(append([]Message{}, history[start:]...), reply) {
		if m.Kind == MsgMessage {
			fmt.Fprintf(&t, "%s: %s\n", labelOf(m), truncate(contextText(m), 600))
		}
	}
	var ask strings.Builder
	fmt.Fprintf(&ask, "Here is the latest part of a conversation:\n\n%s\n", t.String())
	if b.Appearance != "" {
		fmt.Fprintf(&ask, "If %s appears in the clip, %s looks like this: %s\n\n", b.Label(), b.Label(), b.Appearance)
	}
	who := "Someone"
	if asker != nil {
		who = labelOf(*asker)
	}
	fmt.Fprintf(&ask, "%s asked %s for a video. Describe the short clip %s sends back, as one paragraph under 80 words: "+
		"who or what is shown and how they look, what moves and how, the setting, lighting, and the camera (close-up, slow pan, tracking shot...). "+
		"Plain description only: no title, no lists, no sound or speech.", who, b.Label(), b.Label())
	temp := 0.5
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := cm.Chat(ctx, llm.ChatRequest{Model: b.Model, Temperature: &temp, MaxTokens: 220,
		Messages: []llm.ChatMessage{{Role: llm.RoleSystem, Content: videoPromptWriter}, {Role: llm.RoleUser, Content: ask.String()}}})
	out := ""
	if err == nil {
		out = videoMarkerRe.ReplaceAllString(cleanPrompt(resp.Content), "$1")
	} else {
		s.log.Printf("chat: writing video prompt for %s: %v", b.Name, err)
	}
	if out == "" || isNo(out) {
		if asker == nil {
			return ""
		}
		out = fallbackPrompt(asker.Content)
	}
	return out
}
