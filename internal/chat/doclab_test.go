package chat

import (
	"os"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/docreader"
	"mcpserver/internal/llm"
)

func labModel() *scripted {
	return &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys := ""
		if req.Messages[0].Role == llm.RoleSystem {
			sys = req.Messages[0].Content
		}
		last := req.Messages[len(req.Messages)-1]
		switch {
		case len(last.Images) == 1:
			if strings.Contains(last.Content, "page 1 of") {
				return llm.ChatResponse{Content: "Page one has its own text: the return policy is thirty days."}
			}
			return llm.ChatResponse{Content: "Receipt: coffee 4.50, total 4.50"}
		case strings.Contains(sys, "test questions"):
			return llm.ChatResponse{Content: "<think>hmm</think>Here: [{\"question\":\"What did the coffee cost?\",\"answer\":\"4.50\"},{\"question\":\"How long is the return policy?\",\"answer\":\"thirty days\"}]"}
		case strings.Contains(sys, "Answer the question using only"):
			q := last.Content[strings.LastIndex(last.Content, "Question:"):]
			if strings.Contains(q, "coffee") && strings.Contains(last.Content, "coffee 4.50") {
				return llm.ChatResponse{Content: "It cost $4.50."}
			}
			if strings.Contains(q, "return") && strings.Contains(last.Content, "thirty days") {
				return llm.ChatResponse{Content: "Thirty days."}
			}
			return llm.ChatResponse{Content: "not in the document"}
		case strings.Contains(sys, "You grade"):
			if strings.Contains(last.Content, "not in the document\n") {
				return llm.ChatResponse{Content: `{"pass": false, "reason": "no answer"}`}
			}
			return llm.ChatResponse{Content: `{"pass": true, "reason": "same answer"}`}
		}
		return llm.ChatResponse{Content: "ok"}
	}}
}

func waitLab(t *testing.T, svc *Service, owner, id string) Comparison {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		c, err := svc.GetComparison(owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Status == "ready" {
			return c
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the comparison didn't finish")
	return Comparison{}
}

func TestDocumentLab(t *testing.T) {
	if !docreader.CanRender() {
		t.Skip("pdftoppm isn't installed")
	}
	svc, _ := filesService(t, labModel())
	ctx := t.Context()
	ann := User{ID: "ann"}
	if _, err := svc.SaveBot(ctx, Bot{Name: "kai", Backend: "fake", Owner: "ann"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	_, tk, _, _ := fakeReaders(t)
	if err := svc.SaveDocReaders(ctx, []DocReader{{Name: "tika", Kind: "tika", URL: tk.URL}, {Name: "eyes", Kind: "vision", Backend: "fake"}}); err != nil {
		t.Fatal(err)
	}
	scan, _ := os.ReadFile("../docs/testdata/scanned.pdf")
	if _, err := svc.AddLabDoc(ctx, "ann", "tool.exe", []byte("MZ")); err == nil {
		t.Fatal("a program in the lab")
	}
	d, err := svc.AddLabDoc(ctx, "ann", "scan.pdf", scan)
	if err != nil || d.Kind != "pdf" || d.Pages != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if len(svc.LabDocs("bo")) != 0 || len(svc.LabDocs("ann")) != 1 {
		t.Fatal("test files aren't private")
	}
	c, err := svc.StartComparison(ctx, "ann", LabSource{Doc: d.ID})
	if err != nil || len(c.Methods) != 4 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := svc.StartComparison(ctx, "bo", LabSource{Doc: d.ID}); err == nil {
		t.Fatal("bo compared ann's file")
	}
	c = waitLab(t, svc, "ann", c.ID)
	by := map[string]LabMethod{}
	for _, m := range c.Methods {
		by[m.Key] = m
	}
	// The Lounge alone misses page 2; vision reads both; Tika (fake) fails on a PDF.
	if by["lounge"].Status != "done" || by["lounge"].Quality.Grade == "good" || by["r:eyes"].Status != "done" || by["r:tika"].Status != "failed" || by["auto"].Status != "done" {
		t.Fatalf("%+v", c.Methods)
	}
	pages, n, err := svc.LabPage("ann", c.ID, 2)
	if err != nil || n != 2 || !strings.Contains(pages["r:eyes"], "coffee") || pages["lounge"] != "" {
		t.Fatalf("%v %d %v", pages, n, err)
	}
	if _, err := svc.GetComparison("bo", c.ID); err == nil {
		t.Fatal("bo saw ann's comparison")
	}
	if pic, typ, err := svc.LabPagePicture(ctx, "ann", c.ID, 1); err != nil || typ != "image/jpeg" || len(pic) < 100 {
		t.Fatalf("%s %v", typ, err)
	}

	// Questions: drafted, then approved.
	if _, err := svc.AskLabQuestions(ctx, ann, c.ID, LabGrading{AnswerBot: "kai", Contains: true}); err == nil {
		t.Fatal("asked with only drafts")
	}
	c, err = svc.DraftLabQuestions(ctx, ann, c.ID, "kai", 2)
	if err != nil || len(c.Questions) != 2 || !c.Questions[0].Draft {
		t.Fatalf("%+v %v", c.Questions, err)
	}
	if _, err := svc.DraftLabQuestions(ctx, User{ID: "bo"}, c.ID, "kai", 2); err == nil {
		t.Fatal("bo drafted on ann's comparison")
	}
	qs := c.Questions
	for i := range qs {
		qs[i].Draft = false
	}
	qs = append(qs, LabQuestion{Question: "Who signed it?", Answer: "Nobody", Draft: true}) // not approved: not asked
	if _, err := svc.SaveLabQuestions(ctx, "ann", c.ID, append(qs, LabQuestion{Question: "No answer?"})); err == nil {
		t.Fatal("a question without an answer")
	}
	if _, err := svc.SaveLabQuestions(ctx, "ann", c.ID, qs); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AskLabQuestions(ctx, ann, c.ID, LabGrading{AnswerBot: "kai", Contains: true, Judge: true}); err != nil {
		t.Fatal(err)
	}
	c = waitLab(t, svc, "ann", c.ID)
	for _, m := range c.Methods {
		by[m.Key] = m
	}
	if by["r:eyes"].Asked != 2 || by["r:eyes"].Correct != 2 || by["lounge"].Correct != 1 || by["r:tika"].Asked != 0 {
		t.Fatalf("%+v\n%+v", c.Methods, c.Answers)
	}

	// Use the vision model's text: into kai's library.
	ref, err := svc.UseLabMethod(ctx, "ann", c.ID, "r:eyes", "kai")
	if err != nil || ref.Read == nil || ref.Read.Reader != "eyes" {
		t.Fatalf("%+v %v", ref, err)
	}
	if text, _ := svc.media.DocText(libraryScope("kai"), ref.ID); !strings.Contains(text, "coffee 4.50") {
		t.Fatalf("library text: %q", text)
	}
	// A comparison of the library document, then using the Lounge's own text
	// replaces it in place.
	c2, err := svc.StartComparison(ctx, "ann", LabSource{Bot: "kai", Doc: ref.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitLab(t, svc, "ann", c2.ID)
	ref2, err := svc.UseLabMethod(ctx, "ann", c2.ID, "lounge", "")
	if err != nil || ref2.ID == ref.ID || len(svc.Library("kai")) != 1 {
		t.Fatalf("%+v %v %d", ref2, err, len(svc.Library("kai")))
	}
	// Deleting the test file deletes its comparison; deleting the account, the rest.
	if err := svc.DeleteLabDoc(ctx, "ann", d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetComparison("ann", c.ID); err == nil {
		t.Fatal("comparison kept")
	}
	svc.forgetLab(ctx, "ann")
	if len(svc.Comparisons("ann")) != 0 {
		t.Fatal("lab kept after the account went")
	}
}

func TestLabNorm(t *testing.T) {
	if !strings.Contains(labNorm("The total was $1,200.00 in March"), labNorm("1200.00")) {
		t.Fatal("thousands")
	}
	if labNorm("  A\n b ") != "a b" {
		t.Fatal(labNorm("  A\n b "))
	}
}

func TestLabCloudBot(t *testing.T) {
	svc, _ := filesService(t, labModel())
	ctx := t.Context()
	if _, err := svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: "http://127.0.0.1:1", APIKey: "k", DefaultModel: "m", Cloud: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "sky", Backend: "cloudy"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.labBot(ctx, User{ID: "ann", IsAdmin: true}, "sky"); err == nil || !strings.Contains(err.Error(), "cloud") {
		t.Fatalf("a cloud bot read a document: %v", err)
	}
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureDocReaderCloud: true}); err != nil {
		t.Fatalf("svc.SetFeatures: %v", err)
	}
	if _, err := svc.labBot(ctx, User{ID: "ann", IsAdmin: true}, "sky"); err != nil {
		t.Fatal(err)
	}
}
