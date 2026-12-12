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
// start stays a start, so OpenAI's automatic caching is unaffected.
func joinSystem(msgs []ChatMessage) []ChatMessage {
	out := make([]ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		if n := len(out); n > 0 && m.Role == RoleSystem && out[n-1].Role == RoleSystem {
			out[n-1].Content = joinNonEmpty(out[n-1].Content, m.Content)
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

// noCacheKey: OpenAI endpoints that refused prompt_cache_key.
var noCacheKey sync.Map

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
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

func cacheKeyRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "prompt_cache_key")
}
