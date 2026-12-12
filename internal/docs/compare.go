package docs

// Compare lines up two documents' text, paragraph by paragraph, and says
// what was added, removed and changed (with the words that changed), so a
// bot can compare versions of a contract or a policy without reading both
// whole.

import (
	"fmt"
	"strings"
)

// Change is one difference.
type Change struct {
	Kind string `json:"kind"` // added, removed, changed
	A    string `json:"a,omitempty"`
	B    string `json:"b,omitempty"`
}

const (
	maxCompareParas = 1500 // paragraphs of each (the comparison table grows with both)
	maxCompareWords = 400
)

func paragraphs(text string) []string {
	text = strings.ReplaceAll(text, PageBreak, "\n\n")
	var out []string
	for _, p := range strings.Split(text, "\n") {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			out = append(out, p)
		}
		if len(out) >= maxCompareParas {
			break
		}
	}
	return out
}

// lcs returns pairs of matching indexes (a longest common subsequence).
func lcs(a, b []string, eq func(x, y string) bool) [][2]int {
	n, m := len(a), len(b)
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if eq(a[i], b[j]) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case eq(a[i], b[j]):
			out = append(out, [2]int{i, j})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

func similar(x, y string) bool {
	wx, wy := strings.Fields(strings.ToLower(x)), strings.Fields(strings.ToLower(y))
	if len(wx) == 0 || len(wy) == 0 {
		return false
	}
	set := map[string]int{}
	for _, w := range wx {
		set[w]++
	}
	common := 0
	for _, w := range wy {
		if set[w] > 0 {
			set[w]--
			common++
		}
	}
	return float64(common)*2/float64(len(wx)+len(wy)) >= 0.5
}

// Compare lists the differences between two texts.
func Compare(a, b string) []Change {
	pa, pb := paragraphs(a), paragraphs(b)
	same := lcs(pa, pb, func(x, y string) bool { return x == y })
	var out []Change
	i, j := 0, 0
	flush := func(ei, ej int) {
		ra, rb := pa[i:ei], pb[j:ej]
		// Pair similar paragraphs as changes; the rest are added or removed.
		pairs := lcs(ra, rb, similar)
		x, y := 0, 0
		for _, p := range pairs {
			for ; x < p[0]; x++ {
				out = append(out, Change{Kind: "removed", A: ra[x]})
			}
			for ; y < p[1]; y++ {
				out = append(out, Change{Kind: "added", B: rb[y]})
			}
			out = append(out, Change{Kind: "changed", A: ra[x], B: rb[y]})
			x++
			y++
		}
		for ; x < len(ra); x++ {
			out = append(out, Change{Kind: "removed", A: ra[x]})
		}
		for ; y < len(rb); y++ {
			out = append(out, Change{Kind: "added", B: rb[y]})
		}
	}
	for _, s := range same {
		flush(s[0], s[1])
		i, j = s[0]+1, s[1]+1
	}
	flush(len(pa), len(pb))
	return out
}

// WordDiff marks a changed paragraph: [-removed-] {+added+}.
func WordDiff(a, b string) string {
	wa, wb := strings.Fields(a), strings.Fields(b)
	if len(wa) > maxCompareWords || len(wb) > maxCompareWords {
		return fmt.Sprintf("[-%s-]\n{+%s+}", a, b)
	}
	pairs := lcs(wa, wb, func(x, y string) bool { return x == y })
	var sb strings.Builder
	x, y := 0, 0
	word := func(s string) {
		if sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(s)
	}
	emit := func(ex, ey int) {
		if x < ex {
			word("[-" + strings.Join(wa[x:ex], " ") + "-]")
		}
		if y < ey {
			word("{+" + strings.Join(wb[y:ey], " ") + "+}")
		}
	}
	for _, p := range pairs {
		emit(p[0], p[1])
		word(wa[p[0]])
		x, y = p[0]+1, p[1]+1
	}
	emit(len(wa), len(wb))
	return sb.String()
}
