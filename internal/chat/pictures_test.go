package chat

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mcpserver/internal/llm"
	"mcpserver/internal/third_party/ximage/bmp"
	"mcpserver/internal/tools"
)

func pngOf(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	img.Set(3, 3, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestPictures(t *testing.T) {
	var looked []string // what the vision model was asked, with a picture
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		last := req.Messages[len(req.Messages)-1]
		if len(last.Images) > 0 {
			looked = append(looked, last.Content)
			return llm.ChatResponse{Content: "A receipt from Cafe Blue, total 12.40."}
		}
		return llm.ChatResponse{Content: "ok"}
	}}
	svc, _ := filesService(t, model)
	svc.SetSecretKey([]byte(strings.Repeat("k", 32)))
	ctx := t.Context()
	svc.CreateUser(ctx, User{ID: "ann", DisplayName: "Ann"})
	svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: "http://127.0.0.1:1", APIKey: "k", DefaultModel: "m", Cloud: true})
	local := Bot{Name: "kai", Backend: "fake", Vision: VisionDirect}
	cloud := Bot{Name: "sky", Backend: "cloudy", Vision: VisionDirect}
	svc.SaveBot(ctx, local)

	// Kinds: BMP (scanner) comes in as PNG; HEIC is off by default.
	var bm bytes.Buffer
	bmp.Encode(&bm, image.NewRGBA(image.Rect(0, 0, 10, 10)))
	ref, err := svc.AddMyDoc(ctx, "ann", "scan.bmp", bm.Bytes(), false)
	if err != nil || !ref.Image || ref.Kind != "png" || ref.Name != "scan.png" {
		t.Fatalf("bmp: %+v %v", ref, err)
	}
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00mif1heic")...)
	if err := svc.CheckPicture("photo.heic", heic); err == nil || !strings.Contains(err.Error(), "HEIC") {
		t.Fatalf("heic: %v", err)
	}
	types := svc.IngestTypes()
	for i := range types {
		if types[i].Key == "photos" {
			types[i].On = false
		}
	}
	svc.SaveIngestTypes(ctx, types)
	if err := svc.CheckPicture("a.png", pngOf(t)); err == nil {
		t.Fatal("photos off, but a PNG passed")
	}
	for i := range types {
		types[i].On = types[i].Key != "heic"
	}
	svc.SaveIngestTypes(ctx, types)

	// A picture shared in Ann's chat with kai, not marked for cloud.
	direct, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "kai"})
	up, err := svc.media.SaveUpload(direct.ID, pngOf(t))
	if err != nil {
		t.Fatal(err)
	}
	pic := ImageRef{ID: up.ID, Source: SourceUpload, Format: up.Ext, Name: "receipt.png", Width: up.Width, Height: up.Height}
	if err := svc.NoteConvImage(ctx, direct.ID, pic, "ann", false); err != nil {
		t.Fatal(err)
	}
	svc.media.SavePictureText(direct.ID, up.ID, "CAFE BLUE TOTAL 12.40")
	hist := []Message{{ConversationID: direct.ID, AuthorKind: KindUser, AuthorID: "ann", Data: map[string]any{"images": []ImageRef{pic}}}}

	// The local bot gets the picture and its text; the cloud bot neither.
	desc, imgs := svc.visionContext(ctx, &direct, local, nil, hist)
	if len(imgs[0]) != 1 || !strings.Contains(desc[up.ID], "CAFE BLUE") {
		t.Fatalf("local: %v %v", desc, len(imgs[0]))
	}
	desc, imgs = svc.visionContext(ctx, &direct, cloud, nil, hist)
	if len(imgs) != 0 || strings.Contains(desc[up.ID], "CAFE") || !strings.Contains(desc[up.ID], "own network only") {
		t.Fatalf("cloud: %v %v", desc, imgs)
	}
	if got := contextTextWith(hist[0], desc); strings.Contains(got, "CAFE") {
		t.Fatalf("cloud prompt: %s", got)
	}
	// Marked by Ann: the cloud bot may see it.
	if err := svc.SetConvImageCloud(ctx, &User{ID: "bo"}, direct.ID, up.ID, true); err == nil {
		t.Fatal("someone else marked Ann's picture")
	}
	if err := svc.SetConvImageCloud(ctx, &User{ID: "ann"}, direct.ID, up.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, imgs = svc.visionContext(ctx, &direct, cloud, nil, hist); len(imgs[0]) != 1 {
		t.Fatal("marked, but the cloud bot didn't get it")
	}
	svc.SetConvImageCloud(ctx, &User{ID: "ann"}, direct.ID, up.ID, false)

	// The tools: the picture is listed (even when it's not recent) and image_view looks at it.
	set := map[string]tools.Tool{}
	defs, _ := svc.docTools(ctx, &direct, local, nil, set, nil)
	names := []string{}
	for _, d := range defs {
		names = append(names, d.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "image_view") {
		t.Fatalf("tools: %v", names)
	}
	out, _ := runDocTool(t, set, "doc_list", `{}`)
	if !strings.Contains(out, "receipt.png") || !strings.Contains(out, "picture 32×24") || !strings.Contains(out, "scan.png") {
		t.Fatal(out)
	}
	out, err = runDocTool(t, set, "image_view", `{"image":"receipt.png","question":"What's the total?"}`)
	if err != nil || !strings.Contains(out, "12.40") || len(looked) == 0 || looked[len(looked)-1] != "What's the total?" {
		t.Fatalf("image_view: %q %v %v", out, err, looked)
	}
	out, _ = runDocTool(t, set, "doc_search", `{"query":"cafe blue total"}`)
	if !strings.Contains(out, "CAFE BLUE") {
		t.Fatalf("search by its text: %s", out)
	}
	// A bot that doesn't see pictures gets what's known, not a model call.
	n := len(looked)
	set2 := map[string]tools.Tool{}
	svc.docTools(ctx, &direct, Bot{Name: "kai", Backend: "fake"}, nil, set2, nil)
	if out, _ := runDocTool(t, set2, "image_view", `{"image":"receipt.png"}`); !strings.Contains(out, "can't see pictures") || !strings.Contains(out, "CAFE BLUE") || len(looked) != n {
		t.Fatalf("no vision: %q", out)
	}
	// The cloud bot can't reach it through the tools either.
	set3 := map[string]tools.Tool{}
	_, note := svc.docTools(ctx, &direct, cloud, nil, set3, nil)
	if _, ok := set3["image_view"]; ok || !strings.Contains(note, "can't see them") {
		t.Fatalf("cloud tools: %v %q", set3, note)
	}
}

// The text in a picture is read by the document readers; a picture that's
// not OK for cloud models never goes to a cloud vision reader.
func TestPictureText(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "A whiteboard with a plan."}}}})
	}))
	defer srv.Close()
	svc, _ := filesService(t, &scripted{})
	svc.SetSecretKey([]byte(strings.Repeat("k", 32)))
	ctx := t.Context()
	dl, _, hits, _ := fakeReaders(t)
	svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: srv.URL, APIKey: "k", DefaultModel: "vl", Cloud: true})
	svc.SetFeatures(ctx, map[string]bool{FeatureDocReaderCloud: true})
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "docling", Kind: "docling", URL: dl.URL}, {Name: "eyes", Kind: "vision", Backend: "cloudy", Model: "vl"}}); err != nil {
		t.Fatal(err)
	}
	ref, err := svc.AddMyDoc(ctx, "ann", "board.png", pngOf(t), false)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := svc.media.DocText(mineScope("ann"), ref.ID)
	if !strings.Contains(text, "Scanned") || hits.Load() == 0 {
		t.Fatalf("text: %q (docling hits %d)", text, hits.Load())
	}
	if calls.Load() != 0 || strings.Contains(text, "whiteboard") {
		t.Fatal("a local-only picture went to the cloud vision model")
	}
	// Marked OK for cloud: the cloud vision model may describe it.
	ref, _ = svc.AddMyDoc(ctx, "ann", "board2.png", pngOf(t), true)
	if text, _ := svc.media.DocText(mineScope("ann"), ref.ID); !strings.Contains(text, "whiteboard") || calls.Load() == 0 {
		t.Fatalf("described: %q", text)
	}
}

// "Describe photos with another model" on another backend: used for the
// description; a cloud one only gets photos marked OK for cloud models.
func TestDescribeOnAnotherBackend(t *testing.T) {
	var calls atomic.Int32
	var gotModel atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		gotModel.Store(req.Model)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "A cat on a red sofa."}}}})
	}))
	defer srv.Close()
	svc, _ := filesService(t, &scripted{})
	ctx := t.Context()
	svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: srv.URL, APIKey: "k", DefaultModel: "m", Cloud: true})
	if _, err := svc.SaveBot(ctx, Bot{Name: "rp", Backend: "fake", Vision: VisionDescribe, VisionModel: "eyes", VisionBackend: "nowhere"}); err == nil {
		t.Fatal("an unknown vision backend was saved")
	}
	if b, err := svc.SaveBot(ctx, Bot{Name: "rp", Backend: "fake", Vision: VisionDescribe, VisionModel: "eyes", VisionBackend: "fake"}); err != nil || b.VisionBackend != "" {
		t.Fatalf("the bot's own backend: %+v %v", b, err)
	}
	b, err := svc.SaveBot(ctx, Bot{Name: "rp", Backend: "fake", Vision: VisionDescribe, VisionModel: "eyes-vl", VisionBackend: "cloudy"})
	if err != nil || b.VisionBackend != "cloudy" {
		t.Fatalf("%+v %v", b, err)
	}
	if svc.botMayUseCloud(b) {
		t.Fatal("the bot itself became a cloud bot")
	}
	conv, _ := svc.OpenDirect(ctx, Participant{Kind: KindUser, ID: "ann"}, Participant{Kind: KindBot, ID: "rp"})
	up, _ := svc.media.SaveUpload(conv.ID, pngOf(t))
	pic := ImageRef{ID: up.ID, Source: SourceUpload, Format: up.Ext, Width: up.Width, Height: up.Height}
	svc.NoteConvImage(ctx, conv.ID, pic, "ann", false)
	hist := []Message{{ConversationID: conv.ID, AuthorKind: KindUser, AuthorID: "ann", Data: map[string]any{"images": []ImageRef{pic}}}}
	desc, _ := svc.visionContext(ctx, &conv, b, nil, hist)
	if calls.Load() != 0 || strings.Contains(desc[up.ID], "cat") {
		t.Fatal("a local-only photo went to the cloud describer")
	}
	svc.SetConvImageCloud(ctx, &User{ID: "ann"}, conv.ID, up.ID, true)
	desc, _ = svc.visionContext(ctx, &conv, b, nil, hist)
	if calls.Load() != 1 || !strings.Contains(desc[up.ID], "cat on a red sofa") || gotModel.Load() != "eyes-vl" {
		t.Fatalf("marked: %d calls, %v, model %v", calls.Load(), desc, gotModel.Load())
	}
	// image_view uses the describer too, under the same rule.
	svc.SetConvImageCloud(ctx, &User{ID: "ann"}, conv.ID, up.ID, false)
	set := map[string]tools.Tool{}
	svc.docTools(ctx, &conv, b, hist, set, nil)
	out, _ := runDocTool(t, set, "image_view", `{"image":"`+up.ID+`","question":"what animal?"}`)
	if calls.Load() != 1 || !strings.Contains(out, "own network only") {
		t.Fatalf("image_view: %q (%d calls)", out, calls.Load())
	}
}
