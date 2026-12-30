package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/imagegen/sdfake"
	"mcpserver/internal/llm"
	"mcpserver/internal/videogen"
	"mcpserver/internal/videogen/comfyfake"
)

func videoService(t *testing.T, model llm.Model, preset string) (*Service, context.Context, *comfyfake.Server) {
	t.Helper()
	svc, ctx, cf, _ := videoServiceSD(t, model, preset)
	return svc, ctx, cf
}

// videoServiceSD also returns the picture generator ("studio"), for stills.
func videoServiceSD(t *testing.T, model llm.Model, preset string) (*Service, context.Context, *comfyfake.Server, *sdfake.Server) {
	t.Helper()
	svc, ctx, sd := imageService(t, model)
	cf := comfyfake.New(t)
	if _, err := svc.SaveVideoBackend(ctx, videogen.Config{Name: "gpu", URL: cf.URL, Preset: preset, APIKey: ""}); err != nil {
		t.Fatal(err)
	}
	return svc, ctx, cf, sd
}

func TestAskedForVideo(t *testing.T) {
	for _, yes := range []string{"send me a video of you dancing", "Can I see a short clip?", "make a little animation of the cat",
		"animate this picture please", "video of the beach please", "could you record a clip for me"} {
		if !AskedForVideo(yes) {
			t.Errorf("missed %q", yes)
		}
	}
	for _, no := range []string{"I watched a video yesterday", "send me a picture", "the movie was great", "what's your favourite clip art"} {
		if AskedForVideo(no) {
			t.Errorf("false alarm %q", no)
		}
	}
}

func TestPersonMakesAndAnimates(t *testing.T) {
	svc, ctx, cf := videoService(t, &scripted{}, videogen.PresetLTX)
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "film", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()

	job, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "waves on a beach"})
	if err != nil || job.ID == "" || job.Backend != "gpu" {
		t.Fatalf("job %+v err %v", job, err)
	}
	waitFor(t, events, func(e Event) bool { return e.Type == "typing" && e.Activity == activityFilming && e.Active })
	e := waitFor(t, events, func(e Event) bool { return e.Type == "message" && len(ImagesOf(*e.Message)) == 1 })
	ref := ImagesOf(*e.Message)[0]
	if !ref.IsVideo() || ref.Format != "mp4" || ref.Prompt != "waves on a beach" || ref.Frames != 97 || ref.Seconds != 4 || e.Message.Content != "waves on a beach" {
		t.Fatalf("video ref %+v msg %q", ref, e.Message.Content)
	}
	if p, ext, err := svc.media.PicturePath(conv.ID, ref.ID); err != nil || ext != "mp4" || p == "" {
		t.Fatalf("not stored: %v %s", err, ext)
	}
	if got := contextText(*e.Message); got != "[video: waves on a beach]" {
		t.Errorf("context text %q", got)
	}

	// Animate a picture: it's uploaded to ComfyUI and keeps its id as From.
	pic, err := svc.Imagine(ctx, ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "a fox in snow", Shape: "portrait"})
	if err != nil {
		t.Fatal(err)
	}
	picID := ImagesOf(pic)[0].ID
	if _, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, FromImage: picID}); err != nil {
		t.Fatal(err)
	}
	e = waitFor(t, events, func(e Event) bool {
		return e.Type == "message" && len(ImagesOf(*e.Message)) == 1 && ImagesOf(*e.Message)[0].IsVideo()
	})
	ref = ImagesOf(*e.Message)[0]
	if ref.From != picID || ref.Source != SourceAnimate || ref.Width >= ref.Height || ref.Prompt != defaultMotion {
		t.Fatalf("animated ref %+v", ref)
	}
	if up, _, _ := cf.Counts(); up != 1 {
		t.Fatalf("uploads %d", up)
	}
	if _, ok := comfyfake.ClassTypes(cf.Last())["LTXVImgToVideo"]; !ok {
		t.Fatal("animate didn't use LTXVImgToVideo")
	}

	// Videos can't be animated again; bad input is refused up front.
	for _, bad := range []VideoParams{
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, FromImage: ref.ID},
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: " "},
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "x", Shape: "round"},
		{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "x", Backend: "nope"},
	} {
		var ie *InputError
		if _, err := svc.MakeVideo(ctx, bad); !errors.As(err, &ie) {
			t.Errorf("%+v: expected InputError, got %v", bad, err)
		}
	}

	// Slideshow lists videos along with pictures.
	all, _ := svc.ConversationImages(ctx, conv.ID)
	if len(all) != 3 || !all[0].Image.IsVideo() || all[1].Image.IsVideo() {
		t.Fatalf("slideshow %+v", all)
	}
}

func TestVideoJobsCancelAndFailure(t *testing.T) {
	svc, ctx, cf := videoService(t, &scripted{}, videogen.PresetWan22)
	cf.Configure(func(s *comfyfake.Server) { s.Gate = make(chan struct{}) })
	defer close(cf.Gate)
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "film", Users: []Participant{{ID: "ann", Name: "Ann"}, {ID: "bob", Name: "Bob"}}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()

	job, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "rain"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "again"}); err == nil {
		t.Fatal("second video should wait for the first")
	}
	if jobs := svc.VideoJobs(conv.ID); len(jobs) != 1 || jobs[0].AuthorID != "ann" {
		t.Fatalf("jobs %+v", jobs)
	}
	if err := svc.CancelVideo(conv.ID, job.ID, "bob", false); err == nil {
		t.Fatal("bob stopped ann's video")
	}
	if err := svc.CancelVideo(conv.ID, job.ID, "ann", false); err != nil {
		t.Fatal(err)
	}
	n := waitFor(t, events, func(e Event) bool { return e.Type == "message" && e.Message.Kind == MsgEvent })
	if !strings.Contains(n.Message.Content, "Ann's video was stopped") {
		t.Fatalf("notice %q", n.Message.Content)
	}
	if len(svc.VideoJobs(conv.ID)) != 0 {
		t.Fatal("job still listed")
	}

	cf.Configure(func(cf *comfyfake.Server) { cf.Gate, cf.Fail = nil, "CUDA out of memory" })
	if _, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "storm"}); err != nil {
		t.Fatal(err)
	}
	n = waitFor(t, events, func(e Event) bool { return e.Type == "message" && e.Message.Kind == MsgEvent })
	if !strings.Contains(n.Message.Content, "couldn't be made") || !strings.Contains(n.Message.Content, "GPU memory") {
		t.Fatalf("notice %q", n.Message.Content)
	}
}

func TestBotVideos(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys := req.Messages[0].Content
		switch {
		case strings.Contains(sys, "video generator"):
			return llm.ChatResponse{Content: "Prompt: Danae, red hair, waves at the camera on a sunny pier, slow push-in"}
		case strings.Contains(lastUser(req), "dance"):
			if !strings.Contains(sys, "[video: what happens in the clip]") {
				t.Error("video instructions missing")
			}
			return llm.ChatResponse{Content: "Watch this!\n[video: Danae twirls on a dance floor, spotlights]"}
		}
		return llm.ChatResponse{Content: "Sure, give me a minute."}
	}}
	svc, ctx, cf, sd := videoServiceSD(t, model, videogen.PresetWan22)
	if _, err := svc.SaveBot(ctx, Bot{Name: "danae", Backend: "fake", VideoBackend: "gpu", VideoMode: VideoInline,
		VideoStyle: "cinematic", Appearance: "red hair", ImageBackend: "studio", VideoStill: true, ImageNegative: "text"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "x", Backend: "fake", VideoBackend: "missing"}); err == nil {
		t.Fatal("accepted a missing video generator")
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "danae"})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()

	// Asked for a video: the reply comes first, then the model writes the prompt.
	res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "send me a video of you saying hi"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Replies[0].Content != "Sure, give me a minute." {
		t.Fatalf("reply %q", res.Replies[0].Content)
	}
	e := waitFor(t, events, func(e Event) bool {
		return e.Type == "message" && e.Message.AuthorID == "danae" && len(ImagesOf(*e.Message)) == 1
	})
	ref := ImagesOf(*e.Message)[0]
	if !ref.IsVideo() || !strings.Contains(ref.Prompt, "waves at the camera") || strings.Contains(ref.Prompt, "Prompt:") || ref.From == "" {
		t.Fatalf("bot video %+v", ref)
	}
	wf := cf.Last()
	var positive string
	for _, n := range wf {
		in := n.(map[string]any)["inputs"].(map[string]any)
		if s, ok := in["text"].(string); ok && strings.Contains(s, "waves") {
			positive = s
		}
	}
	if !strings.HasSuffix(positive, ", cinematic") {
		t.Errorf("video style not applied: %q", positive)
	}
	// The still painted first leaves out what the bot's pictures do.
	if r := sd.Requests(); len(r) == 0 || r[0]["negative_prompt"] != "text, blurry" {
		t.Errorf("the still's negative prompt: %v", r)
	}

	// The bot's own marker: stripped from the reply, clip follows.
	res, _ = svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "dance for me"})
	if r := res.Replies[0].Content; strings.Contains(r, "[video") || r != "Watch this!" {
		t.Fatalf("marker not stripped: %q", r)
	}
	e = waitFor(t, events, func(e Event) bool {
		return e.Type == "message" && e.Message.AuthorID == "danae" && len(ImagesOf(*e.Message)) == 1
	})
	if p := ImagesOf(*e.Message)[0].Prompt; p != "Danae twirls on a dance floor, spotlights" {
		t.Fatalf("marker prompt %q", p)
	}
}

func TestSecondsIn(t *testing.T) {
	for in, want := range map[string]float64{
		"send me a 10 second video of the beach": 10, "make an 8-sec clip": 8, "a 12s video": 12, "ten seconds of rain": 10,
		"a 2.5 second loop": 2.5, "half a minute of waves": 30, "a video of the beach": 0, "wait a minute": 0, "i have 2 sons": 0,
		"rated 5 stars": 0,
	} {
		if got := secondsIn(in); got != want {
			t.Errorf("secondsIn(%q) = %g, want %g", in, got, want)
		}
	}
}

func TestVideoLengthAsked(t *testing.T) {
	svc, ctx, _ := videoService(t, &scripted{}, videogen.PresetLTX) // usual 4 s, up to 10 s
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "film", Users: []Participant{{ID: "ann", Name: "Ann"}}})
	events, stop := svc.Subscribe(conv.ID)
	defer stop()
	clip := func(p VideoParams) ImageRef {
		t.Helper()
		p.ConversationID, p.User = conv.ID, Participant{ID: "ann"}
		// The last clip's message can arrive just before its job is let go.
		for i := 0; ; i++ {
			_, err := svc.MakeVideo(ctx, p)
			if err == nil {
				break
			}
			if i > 100 || !strings.Contains(err.Error(), "on the way") {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		e := waitFor(t, events, func(e Event) bool { return e.Type == "message" && len(ImagesOf(*e.Message)) == 1 })
		return ImagesOf(*e.Message)[0]
	}
	if r := clip(VideoParams{Prompt: "waves", Seconds: 8}); r.Frames != 193 || r.Seconds != 8 {
		t.Errorf("asked for 8 s: %d frames, %g s", r.Frames, r.Seconds)
	}
	if r := clip(VideoParams{Prompt: "a 6 second video of rain"}); r.Seconds != 6 {
		t.Errorf("6 s in the words: %g s", r.Seconds)
	}
	if r := clip(VideoParams{Prompt: "a 45 second video of rain"}); r.Seconds != 10 {
		t.Errorf("too long in the words is kept to the cap: %g s", r.Seconds)
	}
	if _, err := svc.MakeVideo(ctx, VideoParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "x", Seconds: 30}); err == nil || !strings.Contains(err.Error(), "up to 10 seconds") {
		t.Errorf("30 s asked for: %v", err)
	}
}
