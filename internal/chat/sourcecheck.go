package chat

// Source check: when a bot answers from sources (web results, research,
// shared documents, its library), its citations and quotes are checked
// against what it was actually given. A model can cite a source number
// that doesn't exist, a page the document doesn't have, or "quote" words
// nobody wrote; the reply then shows a warning instead of looking sourced.
// (Links are checked separately: links.go.)

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	numRefRe = regexp.MustCompile(`\[(\d{1,3})\]`)
	// [Lease Guide, page 4], [Lease Guide, p. 4], [Lease Guide p4]
	pageRefRe    = regexp.MustCompile(`(?i)\[([^\[\]\n]{2,120}?),?\s+(?:page|p\.?)\s*(\d{1,5})\]`)
	quoteRe      = regexp.MustCompile(`"([^"\n]{20,500})"|“([^”\n]{20,500})”`)
	fenceBlockRe = regexp.MustCompile("(?s)```.*?```")
	ellipsisRe   = regexp.MustCompile(`\.\.\.|…|\[\.\.\.\]`)
)

// sourceCheck is what a reply keeps (data["source_check"]): how many
// citations and quotes were checked, and the ones that weren't in the sources.
type sourceCheck struct {
	Checked int      `json:"checked"`
	Refs    []string `json:"refs,omitempty"`   // "[7]", "[Lease Guide, page 40]"
	Quotes  []string `json:"quotes,omitempty"` // quoted words not found
}

func (c *sourceCheck) problems() int { return len(c.Refs) + len(c.Quotes) }

// checkSources checks reply against evidence (everything the model was
// given for it: instructions with sources, the conversation, tool results).
// Nil when the reply cites and quotes nothing.
func checkSources(reply, evidence string) *sourceCheck {
	reply = fenceBlockRe.ReplaceAllString(reply, "")
	reply = stripLinksForCheck(reply)
	c := &sourceCheck{}
	lowEv := strings.ToLower(evidence)
	seen := map[string]bool{}

	// [n]: the sources are listed as "[n] Title" at the start of a line.
	for _, m := range numRefRe.FindAllStringSubmatch(reply, -1) {
		ref := m[0]
		if seen[ref] {
			continue
		}
		seen[ref] = true
		c.Checked++
		n, _ := strconv.Atoi(m[1])
		if n == 0 || !numberedSource(evidence, n) {
			c.Refs = append(c.Refs, ref)
		}
	}
	// [Document, page N]: the passages are headed "[Document, page N]".
	for _, m := range pageRefRe.FindAllStringSubmatch(reply, -1) {
		ref := m[0]
		if seen[strings.ToLower(ref)] {
			continue
		}
		seen[strings.ToLower(ref)] = true
		c.Checked++
		doc := strings.ToLower(strings.TrimSpace(m[1]))
		if !strings.Contains(lowEv, "["+doc+", page "+m[2]+"]") && !strings.Contains(lowEv, "["+doc+".pdf, page "+m[2]+"]") {
			c.Refs = append(c.Refs, ref)
		}
	}
	// "Quotes" of five words or more: the words must be in the sources
	// (or the conversation). "…" may leave words out between parts.
	normEv := normLeak(evidence)
	for _, m := range quoteRe.FindAllStringSubmatch(reply, -1) {
		q := strings.TrimSpace(m[1] + m[2])
		if len(strings.Fields(q)) < 5 || seen["q:"+q] {
			continue
		}
		seen["q:"+q] = true
		c.Checked++
		found := true
		for _, part := range ellipsisRe.Split(q, -1) {
			p := normLeak(part)
			if len(strings.Fields(p)) < 3 {
				continue // too short to tell
			}
			if !strings.Contains(normEv, p) {
				found = false
				break
			}
		}
		if !found {
			c.Quotes = append(c.Quotes, truncate(q, 200))
		}
	}
	if c.Checked == 0 {
		return nil
	}
	return c
}

var numberedLineRe = regexp.MustCompile(`(?m)^\s*\[(\d{1,3})\]\s`)

func numberedSource(evidence string, n int) bool {
	for _, m := range numberedLineRe.FindAllStringSubmatch(evidence, -1) {
		if v, _ := strconv.Atoi(m[1]); v == n {
			return true
		}
	}
	return false
}

// stripLinksForCheck: in [text](url) the brackets are a link, not a citation.
var mdLinkRe = regexp.MustCompile(`\[[^\[\]\n]*\]\([^)\s]+\)`)

func stripLinksForCheck(s string) string {
	return mdLinkRe.ReplaceAllStringFunc(s, func(l string) string {
		if numRefRe.MatchString(l[:strings.Index(l, "](")+1]) {
			return l[:strings.Index(l, "](")+1] // [3](url) still cites 3
		}
		return ""
	})
}

// turnHadSources: the bot was given sources to answer from this turn.
func turnHadSources(web *webTurn, system string) bool {
	return web.data() != nil || strings.Contains(system, "Documents shared in this conversation") ||
		strings.Contains(system, "From your reference library")
}
