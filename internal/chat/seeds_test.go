package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"mcpserver/internal/llm"
)

// Bots see each picture's seed and can reuse it, with other settings.
func TestBotsReuseSeeds(t *testing.T) {
	replies := []string{
		"Here you go!\n[image: a red fox in snow]",
		"Same look, new pose:\n[image: the fox curled up asleep | seed=last | variation=0.2]",
		"[image: a fox at night | seed=12345 | steps=30 | cfg=5.5 | sampler=DPM++ 2M | shape=portrait]",
		"[image: a fox in spring (seed 999)]",
		"[image: a fox | seed=banana | steps=9000]",
	}
	n := 0
	model := &scripted{reply: func(req llm.ChatRequest, _ int) llm.ChatResponse {
		r := replies[n]
		n++
		return llm.ChatResponse{Content: r}
	}}
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kit", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kit"})
	send := func() Message {
		res, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "a picture please"})
		if err != nil {
			t.Fatal(err)
		}
		return res.Replies[0]
	}
	first := ImagesOf(send())[0]
	if first.Seed != 4242 || first.Settings == nil || first.Settings.Sampler != "Euler a" || first.Settings.Steps != 25 {
		t.Fatalf("first picture: %+v %+v", first, first.Settings)
	}
	second := ImagesOf(send())[0]
	body := sd.Requests()[1]
	if body["seed"] != float64(4242) || body["subseed_strength"] != 0.2 || second.Prompt != "the fox curled up asleep" {
		t.Fatalf("seed=last: %v / %+v", body, second)
	}
	if !strings.Contains(model.reqs[1].Messages[0].Content, "seed=last") {
		t.Fatal("instructions don't explain seeds")
	}
	sawSeed := false
	for _, m := range model.reqs[1].Messages {
		sawSeed = sawSeed || strings.Contains(m.Content, "(picture: a red fox in snow, seed 4242)")
	}
	if !sawSeed {
		t.Fatal("the bot can't see the earlier picture's seed")
	}
	third := ImagesOf(send())[0]
	body = sd.Requests()[2]
	if body["seed"] != float64(12345) || body["steps"] != float64(30) || body["cfg_scale"] != 5.5 || body["sampler_name"] != "DPM++ 2M" ||
		body["height"].(float64) <= body["width"].(float64) || third.Seed != 12345 || third.Settings.CFGScale != 5.5 {
		t.Fatalf("settings: %v / %+v", body, third.Settings)
	}
	send()
	if sd.Requests()[3]["seed"] != float64(999) {
		t.Fatalf("(seed 999): %v", sd.Requests()[3]["seed"])
	}
	send() // nonsense settings: still a picture, with defaults
	if b := sd.Requests()[4]; b["seed"] != float64(-1) || b["steps"] != float64(25) {
		t.Fatalf("bad settings: %v", b)
	}
}

func TestToolBotSeeds(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		switch n {
		case 0:
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "a", Name: imageToolName, Arguments: json.RawMessage(`{"prompt":"a lighthouse"}`)}}}
		case 2:
			return llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "b", Name: imageToolName, Arguments: json.RawMessage(`{"prompt":"the lighthouse at dawn","use_last_seed":true,"scheduler":"Karras"}`)}}}
		}
		return llm.ChatResponse{Content: "Done."}
	}}
	svc, ctx, sd := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kit", Backend: "fake", ImageBackend: "studio", ImageMode: ImageTool}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kit"})
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "draw"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if out := model.reqs[1].Messages[len(model.reqs[1].Messages)-1].Content; !strings.Contains(out, "seed 4242") {
		t.Fatalf("tool result doesn't give the seed: %s", out)
	}
	if _, err := svc.Send(ctx, SendParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Content: "again, same look"}); err != nil {
		t.Fatalf("svc.Send: %v", err)
	}
	if b := sd.Requests()[1]; b["seed"] != float64(4242) || b["scheduler"] != "Karras" {
		t.Fatalf("use_last_seed: %v", b)
	}
	schema, _ := json.Marshal((&imageTool{}).InputSchema())
	for _, k := range []string{"seed", "use_last_seed", "variation_strength", "steps", "cfg_scale", "sampler", "scheduler"} {
		if !strings.Contains(string(schema), `"`+k+`"`) {
			t.Errorf("tool lacks %s", k)
		}
	}
}

func TestPeoplePickSettings(t *testing.T) {
	svc, ctx, sd := imageService(t, &scripted{})
	conv, _ := svc.CreateConversation(ctx, NewConversation{Kind: ConvRoom, Title: "Art", CreatedBy: "ann", Users: []Participant{{ID: "ann"}}})
	p := ImageParams{ConversationID: conv.ID, User: Participant{ID: "ann"}, Prompt: "a castle"}
	p.Seed, p.VariationStrength, p.Steps, p.Scheduler = 31337, 0.4, 40, "Karras"
	t2 := true
	p.HiresFix = &t2
	m, err := svc.Imagine(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	b := sd.Requests()[0]
	if b["seed"] != float64(31337) || b["subseed_strength"] != 0.4 || b["steps"] != float64(40) || b["enable_hr"] != true || b["scheduler"] != "Karras" {
		t.Fatalf("body: %v", b)
	}
	ref := ImagesOf(m)[0]
	if ref.Seed != 31337 || ref.Settings.Scheduler != "Karras" || ref.Settings.HiresFix == nil || ref.Settings.VariationSeed != 777 {
		t.Fatalf("kept settings: %+v", ref.Settings)
	}
	p.Steps = 500
	if _, err := svc.Imagine(ctx, p); err == nil || !strings.Contains(err.Error(), "steps") {
		t.Fatalf("500 steps: %v", err)
	}
}

// Replies don't show [image: …] lines (or copied picture notes) unless an
// admin turns on the troubleshooting switch.
func TestPictureMarkersHidden(t *testing.T) {
	replies := []string{
		"Here's the fox!\n[image: a red fox in snow | seed=12]",
		"(picture: a red fox in snow, seed 4242)\nSo glad you liked it.",
		"Here it is: [image: a fox at dusk]",
		"Here's the fox!\n[image: a red fox in snow | seed=12]",
	}
	n := 0
	model := &scripted{reply: func(llm.ChatRequest, int) llm.ChatResponse { r := replies[n]; n++; return llm.ChatResponse{Content: r} }}
	svc, ctx, _ := imageService(t, model)
	if _, err := svc.SaveBot(ctx, Bot{Name: "kit", Backend: "fake", ImageBackend: "studio", ImageMode: ImageInline}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "plain", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	} // no pictures at all
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kit"})
	send := func(c string) Message {
		res, err := svc.Send(ctx, SendParams{ConversationID: c, User: Participant{ID: "ann"}, Content: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		return res.Replies[0]
	}
	if m := send(conv.ID); m.Content != "Here's the fox!" || len(ImagesOf(m)) != 1 {
		t.Fatalf("inline: %q", m.Content)
	}
	if m := send(conv.ID); m.Content != "So glad you liked it." {
		t.Fatalf("copied note: %q", m.Content)
	}
	other, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "plain"})
	if m := send(other.ID); m.Content != "Here it is:" || len(ImagesOf(m)) != 0 {
		t.Fatalf("bot without pictures: %q", m.Content)
	}
	svc.SetFeatureDefault(FeaturePictureMarkers, true)
	if m := send(conv.ID); !strings.Contains(m.Content, "[image: a red fox in snow | seed=12]") || len(ImagesOf(m)) != 1 {
		t.Fatalf("troubleshooting on: %q", m.Content)
	}
}
