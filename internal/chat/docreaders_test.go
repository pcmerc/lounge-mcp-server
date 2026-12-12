package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"mcpserver/internal/docreader"
	"mcpserver/internal/docs"
	"mcpserver/internal/llm"
)

// A fake Docling Serve and Tika, counting what they're sent.
func fakeReaders(t *testing.T) (docling, tika *httptest.Server, hits *atomic.Int32, lastKey *atomic.Value) {
	hits = &atomic.Int32{}
	lastKey = &atomic.Value{}
	lastKey.Store("")
	docling = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		hits.Add(1)
		lastKey.Store(r.Header.Get("X-Api-Key"))
		if r.Method != "POST" || r.URL.Path != "/v1/convert/file" {
			http.Error(w, "no", 404)
			return
		}
		f, fh, err := r.FormFile("files")
		if err != nil || r.FormValue("to_formats") != "md" || r.FormValue("do_ocr") != "true" {
			http.Error(w, "bad form", 400)
			return
		}
		if _, err := io.Copy(io.Discard, f); err != nil {
			t.Errorf("io.Copy: %v", err)
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"status": "success", "document": map[string]any{
			"md_content": "# Scanned " + fh.Filename + "\n\n| Item | Amount |\n|---|---|\n| Rent | 1200.00 |\n\n<!-- image -->\n",
		}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	tika = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			if _, err := w.Write([]byte("Apache Tika 3.1.0")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		hits.Add(1)
		if r.Method != "PUT" || r.Header.Get("Accept") != "text/plain" {
			http.Error(w, "no", http.StatusMethodNotAllowed)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(string(b), "{\\rtf") {
			if _, err := w.Write([]byte("Minutes of the meeting, read by Tika.")); err != nil {
				t.Errorf("w.Write: %v", err)
			}
			return
		}
		w.WriteHeader(422)
	}))
	t.Cleanup(docling.Close)
	t.Cleanup(tika.Close)
	return
}

func TestDocReadersSettings(t *testing.T) {
	svc, _ := filesService(t, &scripted{})
	if err := svc.SetSecretKey([]byte(strings.Repeat("k", 32))); err != nil {
		t.Fatalf("svc.SetSecretKey: %v", err)
	}
	ctx := t.Context()
	dl, tk, _, _ := fakeReaders(t)
	bad := [][]DocReader{
		{{Name: "Bad Name!", Kind: "tika", URL: tk.URL}},
		{{Name: "a", Kind: "tika", URL: "ftp://x"}},
		{{Name: "a", Kind: "tika", URL: "http://u:p@x"}},
		{{Name: "a", Kind: "shell", URL: tk.URL}},
		{{Name: "a", Kind: "vision", Backend: "nope"}},
		{{Name: "a", Kind: "tika", URL: tk.URL, Language: "eng; rm -rf"}},
		{{Name: "a", Kind: "tika", URL: tk.URL}, {Name: "a", Kind: "tika", URL: tk.URL}},
		{{Name: "a", Kind: "vision", Backend: "fake", MaxPages: 999}},
	}
	for i, l := range bad {
		if err := svc.SaveDocReaders(ctx, l); err == nil {
			t.Errorf("case %d saved", i)
		}
	}
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "docling", Kind: "docling", URL: dl.URL + "/", APIKey: "s3cret", Language: "eng+deu"}}); err != nil {
		t.Fatal(err)
	}
	// The key is sealed in the settings, never shown, and kept when saved again without one.
	if raw := svc.settingValues()[docReadersKey]; strings.Contains(raw, "s3cret") {
		t.Fatalf("key stored in the clear: %s", raw)
	}
	list := svc.DocReaders()
	if len(list) != 1 || list[0].APIKey != "" || !list[0].HasKey || list[0].URL != dl.URL {
		t.Fatalf("%+v", list)
	}
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "docling", Kind: "docling", URL: dl.URL}}); err != nil || svc.docReaders()[0].APIKey != "s3cret" {
		t.Fatalf("key lost: %v", err)
	}
	if msg, err := svc.ProbeDocReader(ctx, DocReader{Name: "t", Kind: "tika", URL: tk.URL}); err != nil || !strings.Contains(msg, "Tika") {
		t.Fatalf("probe: %q %v", msg, err)
	}
	if _, err := svc.ProbeDocReader(ctx, DocReader{Name: "x", Kind: "tika", URL: "http://127.0.0.1:1"}); err == nil {
		t.Fatal("a closed port answered")
	}
}

func TestReadingScans(t *testing.T) {
	if !docreader.CanRender() {
		t.Skip("pdftoppm isn't installed")
	}
	pages := 0
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		m := req.Messages[len(req.Messages)-1]
		if len(m.Images) == 1 && m.Images[0].MIME == "image/jpeg" && strings.Contains(m.Content, "page 2 of 2") {
			pages++
			return llm.ChatResponse{Content: "Receipt: coffee 4.50, total 4.50"}
		}
		if len(m.Images) == 1 && m.Images[0].MIME == "image/png" {
			return llm.ChatResponse{Content: "A photo of an invoice: 120.00 due"}
		}
		return llm.ChatResponse{Content: "?"}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	pdf, _ := os.ReadFile("../docs/testdata/scanned.pdf")
	plain, _ := os.ReadFile("../docs/testdata/simple.pdf")
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "ann"}}, Bots: []string{"kai"}})

	// No readers: page 1's text is kept, and the note says page 2 wasn't read.
	d, err := svc.SaveDocument(ctx, conv.ID, "scan.pdf", pdf, true)
	if err != nil || d.Read == nil || d.Read.Empty != 1 || !strings.Contains(strings.Join(d.Read.Notes, " "), "no document reader") {
		t.Fatalf("%+v %v", d, err)
	}
	// An unknown format, with no readers: says an admin can add one.
	if _, err := svc.SaveDocument(ctx, conv.ID, "minutes.rtf", []byte(`{\rtf1 Minutes}`), true); err == nil || !strings.Contains(err.Error(), "Document readers") {
		t.Fatalf("rtf: %v", err)
	}

	// A vision model reads only the page without text.
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "eyes", Kind: "vision", Backend: "fake", Model: "qwen-vl"}}); err != nil {
		t.Fatal(err)
	}
	d, err = svc.SaveDocument(ctx, conv.ID, "scan.pdf", pdf, true)
	if err != nil || d.Read == nil || d.Read.Method != "text+vision" || d.Read.Reader != "eyes" || pages != 1 {
		t.Fatalf("%+v %+v %v (pages %d)", d, d.Read, err, pages)
	}
	text, _ := svc.media.DocText(conv.ID, d.ID)
	if !strings.Contains(text, "thirty days") || !strings.Contains(text, "coffee 4.50") {
		t.Fatalf("text: %q", text)
	}
	// A PDF with text everywhere is never sent.
	before := len(model.reqs)
	if d, err := svc.SaveDocument(ctx, conv.ID, "policy.pdf", plain, true); err != nil || d.Read != nil || len(model.reqs) != before {
		t.Fatalf("plain pdf: %+v %v", d, err)
	}
	// Pictures of pages go to a vision model in a library.
	pic, _ := os.ReadFile("testdata/dot.png")
	if len(pic) > 0 {
		ref, err := svc.AddLibraryDocument(ctx, "kai", "invoice.png", "ann", pic)
		if err != nil || ref.Read == nil || ref.Read.Method != "vision" {
			t.Fatalf("png: %+v %v", ref, err)
		}
	}

	// Docling first, then Tika for what Docling can't read; the vision model
	// isn't asked when a server read the file.
	dl, tk, hits, key := fakeReaders(t)
	if err := svc.SaveDocReaders(ctx, []DocReader{
		{Name: "docling", Kind: "docling", URL: dl.URL, APIKey: "k1"},
		{Name: "tika", Kind: "tika", URL: tk.URL},
		{Name: "eyes", Kind: "vision", Backend: "fake", Model: "qwen-vl"},
	}); err != nil {
		t.Fatal(err)
	}
	before = len(model.reqs)
	d, err = svc.SaveDocument(ctx, conv.ID, "scan.pdf", pdf, true)
	if err != nil || d.Read.Method != "docling" || len(model.reqs) != before || key.Load() != "k1" {
		t.Fatalf("%+v %+v %v", d, d.Read, err)
	}
	text, _ = svc.media.DocText(conv.ID, d.ID)
	if !strings.Contains(text, "| Rent | 1200.00 |") || strings.Contains(text, "<!-- image -->") {
		t.Fatalf("docling text: %q", text)
	}
	// Docling down: Tika is next (it reads RTF), and the note says so.
	dl.Close()
	d, err = svc.SaveDocument(ctx, conv.ID, "minutes.rtf", []byte(`{\rtf1 Minutes}`), true)
	if err != nil || d.Kind != "rtf" || d.Read.Reader != "tika" || !strings.Contains(strings.Join(d.Read.Notes, " "), "docling") {
		t.Fatalf("%+v %v", d, err)
	}
	if hits.Load() < 2 {
		t.Fatalf("hits %d", hits.Load())
	}
	// Turned off: skipped.
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "tika", Kind: "tika", URL: tk.URL, Off: true}}); err != nil {
		t.Fatal(err)
	}
	if svc.DocReadersOn() {
		t.Fatal("still on")
	}
	if _, err := svc.SaveDocument(ctx, conv.ID, "minutes.rtf", []byte(`{\rtf1 Minutes}`), true); err == nil {
		t.Fatal("read by a reader that's off")
	}
}

func TestCloudVisionNeedsSwitch(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "Cloud read: 42.00"}}}}); err != nil {
			t.Errorf("json.NewEncoder(w).Encode: %v", err)
		}
	}))
	defer srv.Close()
	svc, _ := filesService(t, &scripted{})
	ctx := t.Context()
	if _, err := svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: srv.URL, APIKey: "k", DefaultModel: "vl", Cloud: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "cloud-eyes", Kind: "vision", Backend: "cloudy"}}); err != nil {
		t.Fatal(err)
	}
	pic, _ := os.ReadFile("testdata/dot.png")
	_, info, err := svc.readDocument(ctx, "bill.png", pic)
	if err == nil || calls.Load() != 0 || !strings.Contains(strings.Join(info.Notes, " "), "cloud") {
		t.Fatalf("sent to a cloud model with the switch off: %v %+v (calls %d)", err, info, calls.Load())
	}
	if msg, _ := svc.ProbeDocReader(ctx, DocReader{Kind: "vision", Backend: "cloudy"}); docreader.CanRender() && !strings.Contains(msg, "cloud") {
		t.Fatalf("probe: %q", msg)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureDocReaderCloud: true}); err != nil {
		t.Fatal(err)
	}
	r, info, err := svc.readDocument(ctx, "bill.png", pic)
	if err != nil || calls.Load() != 1 || !strings.Contains(r.Text, "42.00") || info.Method != "vision" {
		t.Fatalf("%+v %+v %v", r, info, err)
	}
	_ = docs.PageBreak
}
