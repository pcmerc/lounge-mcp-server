package llm

// Some models don't know where their turn ends: a model imported into
// Ollama without its chat template (or its stop words), or a base model
// rather than a chat one. They write their end-of-turn marker as text and
// carry on, inventing the user's next message and answering it:
//
//	Yes, I can help.<|im_end|>
//	<|im_start|>user
//	Thanks!<|im_end|>
//
// So a reply ends at the first such marker: the rest is cut off, and a
// streamed reply stops there (the server is told to stop generating).

import "strings"

// turnMarkers are the chat formats' end-of-turn and start-of-turn tokens
// (ChatML, Llama 3, Phi, Gemma, Mistral, Zephyr and plain GPT-style).
var turnMarkers = []string{
	"<|im_end|>", "<|im_start|>", // ChatML (Qwen, Hermes, many fine-tunes)
	"<|eot_id|>", "<|start_header_id|>", "<|end_header_id|>", // Llama 3
	"<|end|>", "<|user|>", "<|assistant|>", "<|system|>", // Phi, Zephyr
	"<end_of_turn>", "<start_of_turn>", // Gemma
	"<|endoftext|>", "<|end_of_text|>", "</s>", "[INST]", // GPT-2 style, Llama 2, Mistral
}

// cutAtTurnEnd returns s up to the first turn marker, and whether it found one.
func cutAtTurnEnd(s string) (string, bool) {
	if !strings.Contains(s, "<") && !strings.Contains(s, "[INST]") {
		return s, false
	}
	at := -1
	for _, m := range turnMarkers {
		if i := strings.Index(s, m); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		return s, false
	}
	return strings.TrimRight(s[:at], " \t\r\n"), true
}

// showable is the text that can be shown while streaming: without a partly
// written marker at the end ("<|im_"), which may turn out to be one.
func showable(s string) string {
	i := strings.LastIndexAny(s, "<[")
	if i < 0 || len(s)-i > 20 {
		return s
	}
	tail := s[i:]
	for _, m := range turnMarkers {
		if strings.HasPrefix(m, tail) {
			return s[:i]
		}
	}
	return s
}

// ---------------------------------------------------------------- writing for others

// In a group conversation, messages from others reach the model as
// "Name: text". A model that treats that as a script carries on writing it:
// its reply, then a line for the person ("Sam: Sounds great!"), a line for
// another bot, and so on. ChatRequest.Speakers lists the others' names; a
// reply ends where a line starts with one of them and a colon.

// speakerAt reports whether line (one line, no newline) starts with
// "Name:" for one of the speakers ("**Name:**" and "Name :" too).
func speakerAt(line string, speakers []string) bool {
	l := strings.TrimLeft(line, " \t*_>")
	for _, n := range speakers {
		if n == "" || len(l) <= len(n) || !strings.EqualFold(l[:len(n)], n) {
			continue
		}
		rest := strings.TrimLeft(l[len(n):], " *_")
		if strings.HasPrefix(rest, ":") {
			return true
		}
	}
	return false
}

// cutAtSpeaker returns s up to the first line that starts with another
// speaker's name, and whether it found one. That includes the first line:
// a reply that opens with "Sam:" is written as Sam (bots address people
// with "Sam," or @sam), so nothing of it is the bot's own.
func cutAtSpeaker(s string, speakers []string) (string, bool) {
	if len(speakers) == 0 {
		return s, false
	}
	at := 0
	for at < len(s) {
		end := strings.IndexByte(s[at:], '\n')
		line := s[at:]
		if end >= 0 {
			line = s[at : at+end]
		}
		if speakerAt(line, speakers) {
			return strings.TrimRight(s[:at], " \t\r\n"), true
		}
		if end < 0 {
			break
		}
		at += end + 1
	}
	return s, false
}

// CutAtSpeaker is cutAtSpeaker for other packages (the chat service checks
// the finished reply again, whatever the backend).
func CutAtSpeaker(s string, speakers []string) (string, bool) { return cutAtSpeaker(s, speakers) }

// maybeSpeaker: the unfinished last line could still become "Name:".
func maybeSpeaker(s string, speakers []string) bool {
	i := strings.LastIndexByte(s, '\n')
	if len(speakers) == 0 {
		return false
	}
	l := strings.ToLower(strings.TrimLeft(s[i+1:], " \t*_>"))
	if l == "" {
		return true
	}
	for _, n := range speakers {
		n = strings.ToLower(n)
		if strings.HasPrefix(n, l) || (strings.HasPrefix(l, n) && strings.Trim(l[len(n):], " *_") == "") {
			return true
		}
	}
	return false
}
