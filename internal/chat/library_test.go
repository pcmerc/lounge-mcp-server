package chat

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"mcpserver/internal/docreader"
	"mcpserver/internal/llm"
)

func TestLibraryPagesAndReport(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		if m := req.Messages[len(req.Messages)-1]; len(m.Images) == 1 {
			return llm.ChatResponse{Content: "Receipt: coffee 4.50, bagel 3.25, total 7.75, paid by card at the corner cafe on the first of March."}
		}
		return llm.ChatResponse{Content: "ok"}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	scan, _ := os.ReadFile("../docs/testdata/scanned.pdf")
	d, err := svc.AddLibraryDocument(ctx, "kai", "scan.pdf", "ann", scan)
	if err != nil || d.Quality == nil || d.Quality.Grade == "good" || len(d.Quality.EmptyPages) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	// Pages: text, how many, and whether there's a picture.
	text, pages, pic, err := svc.LibraryPage("kai", d.ID, 1)
	if err != nil || pages != 2 || !strings.Contains(text, "thirty days") || pic != docreader.CanRender() {
		t.Fatalf("%q %d %v %v", text, pages, pic, err)
	}
	if text, _, _, err := svc.LibraryPage("kai", d.ID, 2); err != nil || text != "" {
		t.Fatalf("page 2: %q %v", text, err)
	}
	if _, _, _, err := svc.LibraryPage("kai", d.ID, 3); err == nil {
		t.Fatal("page 3 of 2")
	}
	if _, _, _, err := svc.LibraryPage("lee", d.ID, 1); err == nil {
		t.Fatal("another bot's document")
	}
	if docreader.CanRender() {
		img, typ, err := svc.LibraryPagePicture(ctx, "kai", d.ID, 2)
		if err != nil || typ != "image/jpeg" || !bytes.HasPrefix(img, []byte{0xff, 0xd8}) {
			t.Fatalf("%s %v", typ, err)
		}
		if _, _, err := svc.LibraryPagePicture(ctx, "kai", d.ID, 9); err == nil {
			t.Fatal("drew page 9 of 2")
		}
	}
	// Read again, with a vision model now: same place, better grade, old files gone.
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "eyes", Kind: "vision", Backend: "fake"}}); err != nil {
		t.Fatal(err)
	}
	txt, _ := svc.AddLibraryDocument(ctx, "kai", "notes.txt", "ann", []byte("Plain notes about the office plants and their watering schedule."))
	if !docreader.CanRender() {
		return
	}
	again, err := svc.RereadLibraryDocument(ctx, "kai", d.ID)
	if err != nil || again.ID == d.ID || again.Read == nil || again.Read.Method != "text+vision" || again.AddedAt != d.AddedAt {
		t.Fatalf("%+v %v", again, err)
	}
	list := svc.LibraryReport("kai")
	if len(list) != 2 || list[0].ID != again.ID || list[1].ID != txt.ID || list[0].Quality.Score <= d.Quality.Score {
		t.Fatalf("%+v", list)
	}
	if _, _, err := svc.DocumentFile(libraryScope("kai"), d.ID); err == nil {
		t.Fatal("the old file was kept")
	}
	if p2, _, _, _ := svc.LibraryPage("kai", again.ID, 2); !strings.Contains(p2, "coffee 4.50") {
		t.Fatalf("page 2 now: %q", p2)
	}
}
