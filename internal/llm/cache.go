package llm

// Prompt caching. Cloud providers bill the start of a prompt that matches a
// recent request at a fraction of the price (Anthropic marks where the
// cached part ends; OpenAI caches matching starts on its own). The caller
// arranges a prompt so its start stays the same from one request to the
// next, and marks the ends of those parts with ChatMessage.CacheBreak.
//
// Nothing is cached anywhere new: the provider keeps the start of a prompt
// it was sent anyway, for a few minutes, for the same API key only.

import (
	"net/url"
	"strings"
	"sync"
)

// CacheOptions asks a provider to cache the start of a prompt.
type CacheOptions struct {
	// Long keeps the cache for an hour instead of five minutes (Anthropic;
	// writing it costs more: 2× the input price instead of 1.25×).
	Long bool
	// Key groups requests that share a start (OpenAI's prompt_cache_key):
	// an opaque value, never a name or an ID.
	Key string
}

// maxCacheBreaks is Anthropic's limit of cache_control marks per request.
const maxCacheBreaks = 4

// cacheBreaks: the indexes of req.Messages to mark, at most four; the
// first marks (the fixed start) and the last (the newest) matter most. A
// system message with both a CachePrefix and CacheBreak takes two.
func cacheBreaks(msgs []ChatMessage) map[int]bool {
	var at []int
	for i, m := range msgs {
		if m.CachePrefix > 0 && m.CachePrefix < len(m.Content) && m.Role == RoleSystem {
			at = append(at, i)
		}
		if m.CacheBreak {
			at = append(at, i)
		}
	}
	if len(at) > maxCacheBreaks {
		at = append(at[:maxCacheBreaks-1:maxCacheBreaks-1], at[len(at)-1])
	}
	out := map[int]bool{}
	for _, i := range at {
		out[i] = true
	}
	return out
}

func anthropicCache(o *CacheOptions) map[string]any {
	c := map[string]any{"type": "ephemeral"}
	if o != nil && o.Long {
		c["ttl"] = "1h"
	}
	return c
}

// joinSystem merges consecutive system messages into one: local servers
// and their chat templates often take only one, at the start. A cached
// start stays a start, so OpenAI's automatic caching is unaffected; a
// cache mark at the end of the first becomes its CachePrefix.
func joinSystem(msgs []ChatMessage) []ChatMessage {
	out := make([]ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		if n := len(out); n > 0 && m.Role == RoleSystem && out[n-1].Role == RoleSystem {
			prev := &out[n-1]
			if prev.CacheBreak && m.Content != "" && prev.Content != "" {
				if prev.CachePrefix == 0 {
					prev.CachePrefix = len(prev.Content)
				}
				prev.CacheBreak = false
			}
			prev.Content = joinNonEmpty(prev.Content, m.Content)
			prev.CacheBreak = prev.CacheBreak || m.CacheBreak
			continue
		}
		out = append(out, m)
	}
	return out
}

func joinNonEmpty(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n\n" + b
}

// noCacheKey: OpenAI endpoints that refused prompt_cache_key;
// noCacheMarks: OpenAI models that refused explicit cache marks (those
// before GPT-5.6).
var noCacheKey, noCacheMarks sync.Map

// openAIHost is OpenAI's own API (tests point it elsewhere).
var openAIHost = "api.openai.com"

// sendsCacheKey: only OpenAI's own API gets prompt_cache_key; compatible
// servers may refuse fields they don't know, and have no use for it.
func sendsCacheKey(baseURL, key string, opts *CacheOptions) bool {
	if opts == nil || opts.Key == "" {
		return false
	}
	if _, refused := noCacheKey.Load(key); refused {
		return false
	}
	if baseURL == "" {
		return true
	}
	u, err := url.Parse(baseURL)
	return err == nil && strings.EqualFold(u.Hostname(), openAIHost)
}

func cacheKeyRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "prompt_cache_key")
}

// sendsCacheMarks: explicit cache marks (prompt_cache_breakpoint, with
// prompt_cache_options mode "explicit") go to OpenAI's own API only, for
// requests with marks, until a model refuses them. In explicit mode OpenAI
// writes the cache only at the marks (writes cost 1.25× from GPT-5.6 on),
// not at the end of every prompt, whose end changes every reply.
func sendsCacheMarks(baseURL, key string, opts *CacheOptions) bool {
	if opts == nil {
		return false
	}
	if _, refused := noCacheMarks.Load(key); refused {
		return false
	}
	return sendsCacheKey(baseURL, "", &CacheOptions{Key: "-"})
}

func cacheMarksRefused(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "prompt_cache_options") || strings.Contains(err.Error(), "prompt_cache_breakpoint"))
}

var openAIMark = map[string]any{"mode": "explicit"}

// openAIParts: a message's content as text parts with cache marks, or nil
// when it has nothing to mark. Images (parts already) get the mark on their
// last part.
func openAIParts(m ChatMessage, mark bool, parts []map[string]any) []map[string]any {
	if !mark {
		return nil
	}
	if len(parts) > 0 {
		parts[len(parts)-1]["prompt_cache_breakpoint"] = openAIMark
		return parts
	}
	text := m.Content
	if text == "" {
		return nil
	}
	var out []map[string]any
	if p := m.CachePrefix; m.Role == RoleSystem && p > 0 && p < len(text) {
		out = append(out, map[string]any{"type": "text", "text": text[:p], "prompt_cache_breakpoint": openAIMark})
		text = text[p:]
	}
	part := map[string]any{"type": "text", "text": text}
	if m.CacheBreak || len(out) == 0 {
		part["prompt_cache_breakpoint"] = openAIMark
	}
	return append(out, part)
}
