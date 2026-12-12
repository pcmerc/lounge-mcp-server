package docs

// Quality: how well a document's text came out, for the library's report
// card. It's a set of plain checks, not a model: pages with no text, words
// that don't look like words (OCR errors, fonts that don't map to letters),
// characters that shouldn't be in text, words run together, and how much
// text there is for the pages.

import (
	"fmt"
	"strings"
	"unicode"
)

// Report is a document's quality check.
type Report struct {
	Score        int      `json:"score"`          // 0–100
	Grade        string   `json:"grade"`          // good, fair, poor
	Words        int      `json:"words"`          //
	CharsPerPage int      `json:"chars_per_page"` // PDFs, slides and sheets
	EmptyPages   []int    `json:"empty_pages,omitempty"`
	WordLike     float64  `json:"word_like"` // share of words that look like words
	Common       float64  `json:"common"`    // share of everyday words (the, de, und, …) in the likeliest language
	Odd          float64  `json:"odd"`       // share of characters that don't belong in text
	Tables       int      `json:"tables,omitempty"`
	Issues       []string `json:"issues,omitempty"`
}

// Check grades a document's text. pages: its pages (0 when it has none);
// kind: its kind (pdf, docx, …).
func Check(text string, pages int, kind string) Report {
	var rep Report
	score := 100.0
	if !HasText(text) {
		return Report{Score: 0, Grade: "poor", Issues: []string{"no text"}}
	}
	if kind == "pdf" {
		rep.EmptyPages = EmptyPages(Result{Kind: kind, Text: text, Pages: pages})
	}
	// Characters.
	var letters, odd, all int
	for _, c := range text {
		if c == '\f' || unicode.IsSpace(c) {
			continue
		}
		all++
		switch {
		case unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c):
			letters++
		case unicode.IsPunct(c) || unicode.IsSymbol(c) && c < 0x2500:
		default: // private-use, box drawing, replacement and the like
			odd++
		}
	}
	if all > 0 {
		rep.Odd = round3(float64(odd) / float64(all))
	}
	// Words.
	var good, runTogether, numbers, latinWords int
	common := make([]int, len(stopWords))
	for _, w := range strings.Fields(text) {
		w = strings.TrimFunc(w, func(c rune) bool { return unicode.IsPunct(c) || unicode.IsSymbol(c) })
		if w == "" {
			continue
		}
		rep.Words++
		if r := []rune(w)[0]; unicode.IsLetter(r) && r < 0x250 {
			latinWords++
			lw := strings.ToLower(w)
			for i, l := range stopWords {
				if l[lw] {
					common[i]++
				}
			}
		}
		if looksNumber(w) {
			numbers++
			good++
			continue
		}
		if looksWord(w) {
			good++
		}
		if n := len([]rune(w)); n > 24 && !strings.ContainsAny(w, "/.@:_") && allLetters(w) {
			runTogether++
		}
	}
	if rep.Words > 0 {
		rep.WordLike = round3(float64(good) / float64(rep.Words))
	}
	if latinWords > 0 {
		best := 0
		for _, n := range common {
			best = max(best, n)
		}
		rep.Common = round3(float64(best) / float64(latinWords))
	}
	if pages > 0 {
		rep.CharsPerPage = len([]rune(strings.ReplaceAll(text, PageBreak, ""))) / pages
	}
	rep.Tables = strings.Count(text, "\n|---") + strings.Count(text, "\n| ---") + strings.Count(text, "\n|:--")

	// Penalties, with what they mean in plain words.
	if n := len(rep.EmptyPages); n > 0 && pages > 0 {
		share := float64(n) / float64(pages)
		score -= 60 * share
		if n == pages {
			rep.Issues = append(rep.Issues, "no page has text (a scan that wasn't read)")
		} else {
			rep.Issues = append(rep.Issues, fmt.Sprintf("%d of %d pages have no text (scans?)", n, pages))
		}
	}
	if rep.Words >= 30 {
		switch {
		case rep.WordLike < 0.6:
			score -= 45
			rep.Issues = append(rep.Issues, "many words look garbled (OCR errors, or fonts that don't map to letters)")
		case rep.WordLike < 0.8:
			score -= 20
			rep.Issues = append(rep.Issues, "some words look garbled")
		}
	}
	// Running text in these languages is about a third everyday words; OCR
	// errors break them. (Lists, tables and forms have fewer: a mild mark.)
	if latinWords >= 60 && latinWords*2 > rep.Words && rep.Common < 0.12 && rep.WordLike >= 0.6 {
		score -= 25
		rep.Issues = append(rep.Issues, "few everyday words: the text may be garbled (or it's mostly lists and numbers)")
	}
	switch {
	case rep.Odd > 0.05:
		score -= 30
		rep.Issues = append(rep.Issues, "many characters that don't belong in text")
	case rep.Odd > 0.01:
		score -= 10
		rep.Issues = append(rep.Issues, "a few characters that don't belong in text")
	}
	if rep.Words > 0 && runTogether*50 > rep.Words {
		score -= 15
		rep.Issues = append(rep.Issues, "words run together (missing spaces)")
	}
	if pages > 1 && kind == "pdf" && rep.CharsPerPage < 150 && len(rep.EmptyPages) < pages {
		score -= 15
		rep.Issues = append(rep.Issues, fmt.Sprintf("little text for %d pages (about %d characters a page)", pages, rep.CharsPerPage))
	}
	if score < 0 {
		score = 0
	}
	rep.Score = int(score + 0.5)
	switch {
	case rep.Score >= 80:
		rep.Grade = "good"
	case rep.Score >= 55:
		rep.Grade = "fair"
	default:
		rep.Grade = "poor"
	}
	return rep
}

func round3(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }

func looksNumber(w string) bool {
	digits := 0
	for _, c := range w {
		switch {
		case unicode.IsDigit(c):
			digits++
		case strings.ContainsRune(".,-/:%$€£()+", c):
		default:
			return false
		}
	}
	return digits > 0
}

func allLetters(w string) bool {
	for _, c := range w {
		if !unicode.IsLetter(c) {
			return false
		}
	}
	return true
}

// looksWord: letters (and an apostrophe or hyphen inside), not too long,
// and, in Latin script, with a vowel unless it's short (an abbreviation).
func looksWord(w string) bool {
	r := []rune(w)
	if len(r) > 30 && r[0] < 0x250 { // scripts written without spaces have long "words"
		return false
	}
	latin, vowel, upper, lower := 0, false, 0, 0
	for i, c := range r {
		switch {
		case unicode.IsLetter(c) || unicode.IsMark(c):
			if c < 0x250 {
				latin++
				if strings.ContainsRune("aeiouyAEIOUYàáâäãåèéêëìíîïòóôöõùúûüýÀÁÂÄÃÅÈÉÊËÌÍÎÏÒÓÔÖÕÙÚÛÜÝæøœÆØŒ", c) {
					vowel = true
				}
			}
			if unicode.IsUpper(c) {
				upper++
			} else if unicode.IsLower(c) {
				lower++
			}
		case unicode.IsNumber(c) && c >= 0x3000: // 〇 and other CJK numerals
		case (c == '\'' || c == '’' || c == '-' || c == '.' || c == '&') && i > 0 && i < len(r)-1:
		default:
			return false
		}
	}
	if latin == len(r) && !vowel && len(r) > 4 {
		return false
	}
	// "rEcEipT": case flipping inside a word is a common OCR slip.
	if upper > 1 && lower > 1 && !unicode.IsUpper(r[0]) {
		return false
	}
	return true
}

// stopWords: everyday words of the Lounge's languages (en, es, fr, de, pt).
var stopWords = func() []map[string]bool {
	var out []map[string]bool
	for _, l := range []string{
		"the of and to a in is it that for on was with as at by be this are or from an not have has but you your we our they he she his her which will can all their there if so no one about more were been would when what who may also into than its",
		"de la que el en y a los se del las un por con no una su para es al lo como más pero sus le ya o este sí porque esta entre cuando muy sin sobre también me hasta hay donde quien desde todo nos durante todos uno les ni contra otros ese eso ante ellos e esto mí antes",
		"de la le et les des en un une du que est pour qui dans par sur pas plus ne au avec il ce se sont son sa ses mais ou nous vous elle on aux été cette leur tout être fait comme si y même",
		"der die und in den von zu das mit sich des auf für ist im dem nicht ein eine als auch es an werden aus er hat dass sie nach wird bei einer um am sind noch wie einem über einen so zum war haben nur oder aber vor zur bis mehr durch man",
		"de a o que e do da em um para é com não uma os no se na por mais as dos como mas foi ao ele das tem à seu sua ou ser quando muito há nos já está eu também só pelo pela até isso ela entre era depois sem mesmo aos ter seus",
	} {
		m := map[string]bool{}
		for _, w := range strings.Fields(l) {
			m[w] = true
		}
		out = append(out, m)
	}
	return out
}()
