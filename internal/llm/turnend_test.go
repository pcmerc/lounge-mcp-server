package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCutAtTurnEnd(t *testing.T) {
	for in, want := range map[string]string{
		"Yes, I can help.<|im_end|>\n<|im_start|>user\nThanks<|im_end|>": "Yes, I can help.",
		"Sure.\n<|eot_id|><|start_header_id|>user":                       "Sure.",
		"Hi <end_of_turn>\n<start_of_turn>user":                          "Hi",
		"Use <b>bold</b> or a <|tag":                                     "Use <b>bold</b> or a <|tag",
		"Plain answer.":                                                  "Plain answer.",
	} {
		if got, _ := cutAtTurnEnd(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if showable("Hello <|im_") != "Hello " || showable("a < b") != "a < b" || showable("x [INS") != "x " {
		t.Fatal("showable")
	}
}

// A model that runs past its turn: the stream stops at the marker and the
// invented rest of the dialogue is dropped (streamed and not).
func TestRunawayReplyIsCut(t *testing.T) {
	words := []string{"Yes, I do.", "<|im_", "end|>\n<|im_start|>user\n", "Thanks!", "<|im_end|>"}
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := new(strings.Builder)
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		body.Write(buf[:n])
		if !strings.Contains(body.String(), `"stream":true`) {
			fmt.Fprintf(w, `{"model":"m","message":{"role":"assistant","content":%q},"done":true}`, strings.Join(words, ""))
			return
		}
		fl := w.(http.Flusher)
		for _, wd := range words {
			sent++
			fmt.Fprintf(w, `{"model":"m","message":{"content":%q},"done":false}`+"\n", wd)
			fl.Flush()
		}
		fmt.Fprintln(w, `{"done":true,"done_reason":"stop"}`)
	}))
	defer srv.Close()
	o := &Ollama{BaseURL: srv.URL, Model: "m"}
	var shown []string
	resp, err := o.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}, OnText: func(s string) { shown = append(shown, s) }})
	if err != nil || resp.Content != "Yes, I do." || !resp.RanOn {
		t.Fatalf("%v %q", err, resp.Content)
	}
	for _, s := range shown {
		if strings.Contains(s, "<|") {
			t.Fatalf("showed %q while streaming", s)
		}
	}
	resp, err = o.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}})
	if err != nil || resp.Content != "Yes, I do." {
		t.Fatalf("%v %q", err, resp.Content)
	}
}

func TestCutAtSpeaker(t *testing.T) {
	sp := []string{"TechWiz", "Naughty Goddess", "ann"}
	for in, want := range map[string]string{
		"Hello TechWiz! Glad to see you.\nMe: more\nTechWiz: Well, my fantasy…\nNaughty Goddess: Sure": "Hello TechWiz! Glad to see you.\nMe: more",
		"Hi!\n\n**Naughty Goddess:** Of course":                                                        "Hi!",
		"Hi!\nnaughty goddess : yes":                                                                   "Hi!",
		"TechWiz: Well, I'm picturing us all…\nLine two.":                                              "", // written as TechWiz from the start
		"TechWiz, here goes.\nLine two.":                                                               "TechWiz, here goes.\nLine two.",
		"Ask TechWiz: he knows.\nTechWizard: not a speaker":                                            "Ask TechWiz: he knows.\nTechWizard: not a speaker",
		"Plain.": "Plain.",
	} {
		if got, _ := cutAtSpeaker(in, sp); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
	if !maybeSpeaker("Hi\nNaug", sp) || !maybeSpeaker("Hi\n**TechWiz", sp) || maybeSpeaker("Hi\nSure thing", sp) || maybeSpeaker("Hi", sp) || !maybeSpeaker("Tech", sp) || maybeSpeaker("TechWiz,", sp) {
		t.Fatal("maybeSpeaker")
	}
}

// In a group, a model that goes on to write the others' lines is stopped
// there while streaming, and never shows them.
func TestWritingForOthersIsCut(t *testing.T) {
	words := []string{"Hello TechWiz!", " Glad you're here.\n", "Tech", "Wiz: Well, ", "here's mine\n", "Naughty Goddess: Me too"}
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for _, wd := range words {
			if r.Context().Err() != nil { // the client hung up
				return
			}
			sent++
			fmt.Fprintf(w, `{"model":"m","message":{"content":%q},"done":false}`+"\n", wd)
			fl.Flush()
			time.Sleep(30 * time.Millisecond)
		}
		fmt.Fprintln(w, `{"done":true,"done_reason":"stop"}`)
	}))
	defer srv.Close()
	o := &Ollama{BaseURL: srv.URL, Model: "m"}
	var shown []string
	resp, err := o.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Speakers: []string{"TechWiz", "Naughty Goddess"}, OnText: func(s string) { shown = append(shown, s) }})
	if err != nil || resp.Content != "Hello TechWiz! Glad you're here." || !resp.WroteForOthers || resp.RanOn {
		t.Fatalf("%v %q %+v", err, resp.Content, resp)
	}
	for _, s := range shown {
		if strings.Contains(s, "Wiz:") {
			t.Fatalf("showed %q while streaming", s)
		}
	}
	srv.CloseClientConnections()
	time.Sleep(100 * time.Millisecond)
	if sent == len(words) {
		t.Fatal("the stream wasn't stopped")
	}
}
