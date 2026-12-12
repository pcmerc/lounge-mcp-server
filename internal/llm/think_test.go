package llm

import "testing"

func TestSplitThink(t *testing.T) {
	for _, c := range []struct{ in, reply, thinking string }{
		{"<think>plan it</think>\n\nHere's the script.", "Here's the script.", "plan it"},
		{"  <think>\na\n</think><think>b</think>Done", "Done", "a\n\nb"},
		{"The template opened it.\n</think>\n\nAnswer", "Answer", "The template opened it."},
		{"<think>ran out while thinking", "", "ran out while thinking"},
		{"<thinking>x</thinking>y", "y", "x"},
		{"Use `</think>` to close it.", "Use `</think>` to close it.", ""},
		{"Close it with </think> after.", "Close it with </think> after.", ""},
		{"```xml\n<think>x</think>\n```", "```xml\n<think>x</think>\n```", ""},
		{"Plain reply.", "Plain reply.", ""},
	} {
		r, th := splitThink(c.in)
		if r != c.reply || th != c.thinking {
			t.Errorf("splitThink(%q) = %q, %q; want %q, %q", c.in, r, th, c.reply, c.thinking)
		}
	}
	for in, want := range map[string]string{"<thi": "", "<think>still": "", "<think>a</think>Hi": "Hi", "Hello": "Hello", "<b>bold": "<b>bold"} {
		if got := visibleWhileThinking(in); got != want {
			t.Errorf("visibleWhileThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStreamHidesThinking(t *testing.T) {
	var shown []string
	ts := &textSoFar{fn: func(s string) { shown = append(shown, s) }}
	for _, p := range []string{"<think>", "let me see", "</think>", "Answer."} {
		ts.add(p)
	}
	if got := ts.done(); got != "Answer." || ts.thinking != "let me see" {
		t.Fatalf("done = %q, thinking %q", got, ts.thinking)
	}
	for _, s := range shown {
		if s != "" && s != "Answer." {
			t.Errorf("showed %q while streaming", s)
		}
	}
}
