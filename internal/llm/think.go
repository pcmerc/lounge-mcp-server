package llm

// Reasoning models (Qwen3, DeepSeek-R1, QwQ, …) think before they answer.
// A server that knows the model puts that apart (vLLM's reasoning_content
// with --reasoning-parser, Ollama's thinking), but without that it arrives
// as text in the reply:
//
//	<think>The user wants a script…</think>Here's the script: …
//
// or, when the chat template already opened the tag (DeepSeek-R1), with only
// the closing one. Either way the thinking is taken out of the reply and
// kept as ChatResponse.Thinking, and isn't shown while streaming.

import "strings"

var thinkTags = [][2]string{{"<think>", "</think>"}, {"<thinking>", "</thinking>"}, {"<reasoning>", "</reasoning>"}}

// splitThink returns the reply without its leading thinking, and the
// thinking. Only thinking at the start counts: a reply that mentions the tags
// later (in code, say) is left alone. An opening tag that's never closed means
// the model ran out while still thinking: no reply.
func splitThink(s string) (reply, thinking string) {
	t := strings.TrimLeft(s, " \t\r\n")
	for _, tag := range thinkTags {
		if !strings.HasPrefix(t, tag[0]) {
			continue
		}
		rest := t[len(tag[0]):]
		end := strings.Index(rest, tag[1])
		if end < 0 {
			return "", strings.TrimSpace(rest)
		}
		reply, more := splitThink(rest[end+len(tag[1]):]) // some write more than one block
		return strings.TrimLeft(reply, " \t\r\n"), strings.TrimSpace(joinThought(rest[:end], more))
	}
	// Only the closing tag: the template opened it. Before it, thinking;
	// unless it's inside code the reply is showing.
	// It's on a line of its own, as the template writes it (not `</think>`).
	if i := strings.Index(t, "</think>"); i > 0 && strings.ContainsAny(t[i-1:i], "\n") && !strings.Contains(t[:i], "`") && !strings.Contains(t[:i], "<think") {
		return strings.TrimLeft(t[i+len("</think>"):], " \t\r\n"), strings.TrimSpace(t[:i])
	}
	return s, ""
}

func joinThought(a, b string) string {
	if strings.TrimSpace(b) == "" {
		return a
	}
	return strings.TrimSpace(a) + "\n\n" + b
}

// visibleWhileThinking is what to show of a reply still being written: nothing
// inside a leading thinking block, or of what may be the start of one ("<thi").
func visibleWhileThinking(s string) string {
	t := strings.TrimLeft(s, " \t\r\n")
	if t == "" {
		return s
	}
	for _, tag := range thinkTags {
		if len(t) < len(tag[0]) && strings.HasPrefix(tag[0], t) {
			return ""
		}
	}
	reply, thinking := splitThink(s)
	if thinking != "" || reply != s {
		return reply
	}
	return s
}

// StripThinking drops a model's thinking (<think>…</think> and the like at
// the start) from a reply.
func StripThinking(s string) string {
	reply, _ := splitThink(s)
	return reply
}
