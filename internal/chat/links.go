package chat

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/websearch"
)

// Links in bots' replies. Models copy addresses badly: a space in the middle
// ("…/research lab/2022-…"), a changed word, or an address made up from
// memory that never existed. Before a reply is posted:
//
//  1. Addresses that came from a web search in this conversation are put
//     back exactly as the search gave them, even if the model split them
//     with spaces or swapped characters.
//  2. Other addresses are checked (when web search is set up and checking
//     isn't turned off): does the page exist? Public sites only, a few at a
//     time, briefly.
//  3. The reply keeps each link's status, so the page can mark the ones that
//     didn't work or couldn't be checked.
//
// Bots with web search are also told to copy links exactly and not to give
// links they didn't get from a search.

const (
	LinkFromSearch = "source"  // exactly as a search result gave it
	LinkChecked    = "ok"      // not from a search, but the page is there
	LinkBroken     = "broken"  // not from a search, and it doesn't lead anywhere
	LinkUnchecked  = "unknown" // couldn't be checked

	maxLinkChecks = 6
	linkCheckTime = 6 * time.Second
)

// linkRe finds web addresses as the page links them.
var linkRe = regexp.MustCompile(`https?://[^\s<>"'\x60\]]+`)

// linkInstructions go to bots that can search the web.
const linkInstructions = "When you give a link, copy it exactly as it appears in search results, with no spaces or changes. " +
	"Don't give links you didn't get from a search: name the website or source instead."

// trimLink drops punctuation that ends a sentence rather than the address.
// A closing bracket stays only if the address opened one (Wikipedia's
// Foo_(bar)); otherwise it's the end of "(see https://…)" or a Markdown link.
func trimLink(u string) string {
	for {
		t := strings.TrimRight(u, ".,;:!?*_'\"")
		if strings.HasSuffix(t, ")") && strings.Count(t, "(") < strings.Count(t, ")") {
			t = t[:len(t)-1]
		}
		if t == u {
			return t
		}
		u = t
	}
}

func normLink(u string) string {
	u = strings.ToLower(trimLink(u))
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u = strings.TrimPrefix(u, "www.")
	return strings.TrimRight(u, "/")
}

// squash compares addresses that differ only by what the model put where a
// character was: spaces, %20, -, _ and +.
func squash(u string) string {
	return strings.NewReplacer(" ", "", "%20", "", "-", "", "_", "", "+", "", "\t", "").Replace(normLink(u))
}

// knownLinks: every address a web search gave in this reply or earlier in
// the conversation.
func knownLinks(web *webTurn, history []Message) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	if web != nil {
		web.mu.Lock()
		for _, r := range web.sources {
			add(r.URL)
		}
		web.mu.Unlock()
	}
	for _, m := range history {
		w, _ := m.Data["web"].(map[string]any)
		if w == nil {
			continue
		}
		switch srcs := w["sources"].(type) {
		case []any:
			for _, s := range srcs {
				if r, ok := s.(map[string]any); ok {
					u, _ := r["url"].(string)
					add(u)
				}
			}
		case []websearch.Result:
			for _, r := range srcs {
				add(r.URL)
			}
		}
	}
	return out
}

// repairLinks puts searched addresses back exactly, joining an address the
// model split with spaces. It only joins when the result matches a known
// address, so ordinary text after a link is never swallowed.
func repairLinks(text string, known []string) string {
	if len(known) == 0 {
		return text
	}
	bySquash := map[string]string{}
	for _, k := range known {
		bySquash[squash(k)] = k
	}
	var b strings.Builder
	last := 0
	for _, loc := range linkRe.FindAllStringIndex(text, -1) {
		if loc[0] < last {
			continue
		}
		start, end := loc[0], loc[1]
		best, bestEnd := "", end
		// Try the address alone, then with up to 3 more space-separated pieces.
		cand, pos := text[start:end], end
		for pieces := 0; pieces <= 3; pieces++ {
			if k, ok := bySquash[squash(cand)]; ok {
				best, bestEnd = k, start+len(cand)
			}
			rest := text[pos:]
			if !strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "  ") {
				break
			}
			next := rest[1:]
			n := strings.IndexAny(next, " \n\t<>\"'")
			if n < 0 {
				n = len(next)
			}
			piece := next[:n]
			if piece == "" || strings.Contains(piece, "://") {
				break
			}
			cand += " " + piece
			pos += 1 + n
		}
		if best == "" {
			continue
		}
		// Keep sentence punctuation that followed the address.
		tail := text[start:bestEnd]
		punct := tail[len(trimLink(tail)):]
		b.WriteString(text[last:start])
		b.WriteString(best)
		b.WriteString(punct)
		last = bestEnd
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// settleLinks repairs and checks a reply's links. It returns the text and
// each link's status (nil when there are none).
func (s *Service) settleLinks(ctx context.Context, text string, web *webTurn, history []Message) (string, map[string]string) {
	known := knownLinks(web, history)
	text = repairLinks(text, known)
	found := linkRe.FindAllString(text, -1)
	if len(found) == 0 {
		return text, nil
	}
	knownSet := map[string]bool{}
	for _, k := range known {
		knownSet[normLink(k)] = true
	}
	status := map[string]string{}
	var check []string
	for _, u := range found {
		u = trimLink(u)
		if _, done := status[u]; done {
			continue
		}
		if knownSet[normLink(u)] {
			status[u] = LinkFromSearch
			continue
		}
		status[u] = LinkUnchecked
		if pu, err := url.Parse(u); err == nil && pu.Host != "" && len(check) < maxLinkChecks {
			check = append(check, u)
		}
	}
	if cfg, ok := s.webOn(ctx); ok && !cfg.NoLinkCheck && len(check) > 0 {
		cctx, cancel := context.WithTimeout(ctx, linkCheckTime)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, u := range check {
			wg.Add(1)
			go func(u string) {
				defer wg.Done()
				res := checkLink(cctx, u, linkCheckTime)
				mu.Lock()
				switch res {
				case websearch.LinkOK:
					status[u] = LinkChecked
				case websearch.LinkBroken:
					status[u] = LinkBroken
				}
				mu.Unlock()
			}(u)
		}
		wg.Wait()
	}
	return text, status
}

// checkLink is websearch.CheckLink (tests replace it).
var checkLink = websearch.CheckLink

// SourcesStrict: a bot's links that didn't come from a search and don't
// check out are left out of its replies.
const SourcesStrict = "strict"

const strictLinkInstructions = "Only give a web address if it came from a web search in this conversation or from your reference library. " +
	"Links that can't be checked are removed from your reply, so name the source (the organization, statute, case or document) instead of guessing an address."

// markdownLinkRe is [label](address).
var markdownLinkRe = regexp.MustCompile(`\[([^\]\n]{0,300})\]\((https?://[^\s)]+)\)`)

// dropUnverified removes the links that weren't from a search and didn't
// check out (broken, or couldn't be checked): a Markdown link keeps its
// label, a bare address goes. A short note says how many went.
func dropUnverified(text string, status map[string]string) (string, map[string]string) {
	bad := func(u string) bool {
		st, ok := status[trimLink(u)]
		return ok && st != LinkFromSearch && st != LinkChecked
	}
	n := 0
	text = markdownLinkRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := markdownLinkRe.FindStringSubmatch(m)
		if !bad(sub[2]) {
			return m
		}
		n++
		if strings.TrimSpace(sub[1]) == "" || sub[1] == sub[2] {
			return ""
		}
		return sub[1]
	})
	text = linkRe.ReplaceAllStringFunc(text, func(u string) string {
		t := trimLink(u)
		if !bad(t) {
			return u
		}
		n++
		return u[len(t):] // keep the sentence's punctuation
	})
	if n == 0 {
		return text, status
	}
	kept := map[string]string{}
	for u, st := range status {
		if st == LinkFromSearch || st == LinkChecked {
			kept[u] = st
		}
	}
	// Tidy what's left: "Source: ." and empty brackets.
	text = regexp.MustCompile(`\(\s*\)|<\s*>`).ReplaceAllString(text, "")
	note := "_(1 link left out: it couldn't be confirmed.)_"
	if n > 1 {
		note = fmt.Sprintf("_(%d links left out: they couldn't be confirmed.)_", n)
	}
	text = strings.TrimRight(text, " \n") + "\n\n" + note
	if len(kept) == 0 {
		kept = nil
	}
	return text, kept
}
