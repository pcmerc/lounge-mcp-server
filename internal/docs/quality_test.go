package docs

import (
	"strings"
	"testing"
)

func TestQuality(t *testing.T) {
	clean := strings.Repeat("The rent for March was paid on the first of the month, as agreed in the lease. Total: $1,200.00\n", 20)
	if r := Check(clean, 1, "pdf"); r.Grade != "good" || len(r.Issues) != 0 || r.WordLike < 0.95 {
		t.Fatalf("clean: %+v", r)
	}
	garbled := strings.Repeat("Tbe rnt fr Mrcb wss pqd ön tlie flrst 0f tbe mnth, xs ägrd ln tbe lcsc. Tqtal: $1,2OO.0O\n", 20)
	if r := Check(garbled, 1, "pdf"); r.Grade == "good" || !strings.Contains(strings.Join(r.Issues, " "), "garbled") {
		t.Fatalf("garbled: %+v", r)
	}
	odd := strings.Repeat(" �� rent paid\n", 40)
	if r := Check(odd, 1, "pdf"); r.Grade == "good" || r.Odd < 0.05 {
		t.Fatalf("odd: %+v", r)
	}
	half := clean + PageBreak + "" + PageBreak + clean + PageBreak
	if r := Check(half, 4, "pdf"); len(r.EmptyPages) != 2 || !strings.Contains(r.Issues[0], "2 of 4 pages") {
		t.Fatalf("half: %+v", r)
	}
	if r := Check("", 3, "pdf"); r.Grade != "poor" || r.Score != 0 {
		t.Fatalf("empty: %+v", r)
	}
	run := strings.Repeat("Thequickbrownfoxjumpsoverthelazydog and then the rest of the line reads fine here.\n", 30)
	if r := Check(run, 0, "txt"); !strings.Contains(strings.Join(r.Issues, " "), "run together") {
		t.Fatalf("run: %+v", r)
	}
	table := "| Item | Amount |\n|---|---|\n| Rent | 1200 |\n"
	if r := Check(table+clean, 1, "pdf"); r.Tables != 1 {
		t.Fatalf("tables: %+v", r)
	}
	// Other scripts aren't marked down.
	de := strings.Repeat("Die Miete für März wurde am Ersten des Monats bezahlt, wie im Mietvertrag vereinbart.\n", 20)
	jp := strings.Repeat("三月の家賃は契約どおり月初に支払われました。 合計 一二〇〇ドル\n", 20)
	for _, s := range []string{de, jp} {
		if r := Check(s, 1, "pdf"); r.Grade != "good" {
			t.Fatalf("%q: %+v", s[:20], r)
		}
	}
}
