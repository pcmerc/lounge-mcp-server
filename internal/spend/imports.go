package spend

import (
	"bytes"
	"encoding/csv"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Table is a spreadsheet or CSV export: its header and rows.
type Table struct {
	Header []string   `json:"header"`
	Rows   [][]string `json:"rows"`
}

const maxRows = 50000

// ParseCSV reads a CSV export (comma, semicolon or tab separated), finding
// the header row among the first few (banks often put an account summary
// above it).
func ParseCSV(data []byte) (Table, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	first := string(data[:min(len(data), 4000)])
	sep := ','
	if strings.Count(first, ";") > strings.Count(first, ",") {
		sep = ';'
	}
	if strings.Count(first, "\t") > strings.Count(first, string(sep)) {
		sep = '\t'
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var rows [][]string
	for len(rows) < maxRows {
		rec, err := r.Read()
		if err != nil {
			break
		}
		rows = append(rows, rec)
	}
	return tableFrom(rows)
}

// ParseSheet reads a spreadsheet's text as the docs package writes it (a
// "Sheet: name" line, then rows of tab-separated cells): its first sheet.
func ParseSheet(text string) (Table, error) {
	var rows [][]string
	for i, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "Sheet") && i == 0 {
			continue
		}
		if strings.HasPrefix(line, "\f") || (strings.HasPrefix(line, "Sheet: ") && len(rows) > 0) {
			break
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
		if len(rows) >= maxRows {
			break
		}
	}
	return tableFrom(rows)
}

func tableFrom(rows [][]string) (Table, error) {
	// The header: the first row (of the first 15) that names a date and an amount.
	for i := 0; i < len(rows) && i < 15; i++ {
		m := GuessMapping(rows[i])
		if m.Date >= 0 && (m.Amount >= 0 || m.Debit >= 0 || m.Credit >= 0) {
			return Table{Header: trimAll(rows[i]), Rows: rows[i+1:]}, nil
		}
	}
	if len(rows) == 0 {
		return Table{}, errors.New("no rows")
	}
	return Table{Header: trimAll(rows[0]), Rows: rows[1:]}, nil
}

func trimAll(r []string) []string {
	out := make([]string, len(r))
	for i, v := range r {
		out[i] = strings.TrimSpace(v)
	}
	return out
}

// Mapping says which columns hold what (-1: none).
type Mapping struct {
	Date    int    `json:"date"`
	Desc    int    `json:"desc"`
	Amount  int    `json:"amount"`
	Debit   int    `json:"debit"`  // money out, as a positive number
	Credit  int    `json:"credit"` // money in
	Order   string `json:"order"`  // mdy, dmy
	Flip    bool   `json:"flip"`   // amounts are the other way round (card exports: purchases positive)
	Account string `json:"account,omitempty"`
}

var (
	hDate   = regexp.MustCompile(`(?i)^(transaction |trans\.? |posting |posted |booking |value )?date|^fecha|^datum|^data|^date d|^buchungstag`)
	hDesc   = regexp.MustCompile(`(?i)desc|payee|merchant|details|memo|narrative|name|concepto|libell|verwendungszweck|beschreibung|descri|reference`)
	hAmount = regexp.MustCompile(`(?i)^amount|^value$|^importe|^montant|^betrag|^valor|^sum`)
	hDebit  = regexp.MustCompile(`(?i)debit|withdraw|money out|^out$|paid out|charges?$|cargo|débit|soll|saída`)
	hCredit = regexp.MustCompile(`(?i)credit|deposit|money in|^in$|paid in|abono|crédit|haben|entrada`)
)

// GuessMapping reads a header row.
func GuessMapping(header []string) Mapping {
	m := Mapping{Date: -1, Desc: -1, Amount: -1, Debit: -1, Credit: -1, Order: "mdy"}
	for i, h := range header {
		h = strings.TrimSpace(h)
		switch {
		case m.Date < 0 && hDate.MatchString(h):
			m.Date = i
		case m.Amount < 0 && hAmount.MatchString(h):
			m.Amount = i
		case m.Debit < 0 && hDebit.MatchString(h):
			m.Debit = i
		case m.Credit < 0 && hCredit.MatchString(h):
			m.Credit = i
		case m.Desc < 0 && hDesc.MatchString(h):
			m.Desc = i
		}
	}
	return m
}

// Apply turns a table's rows into transactions. Rows it can't read are
// counted, not fatal.
func (t Table) Apply(m Mapping, year int) ([]Txn, int) {
	var vals []string
	for _, r := range t.Rows {
		if m.Date >= 0 && m.Date < len(r) {
			vals = append(vals, r[m.Date])
		}
	}
	if m.Order == "" {
		m.Order = GuessOrder(vals)
	}
	cell := func(r []string, i int) string {
		if i < 0 || i >= len(r) {
			return ""
		}
		return strings.TrimSpace(r[i])
	}
	var out []Txn
	bad := 0
	for _, r := range t.Rows {
		if strings.TrimSpace(strings.Join(r, "")) == "" {
			continue
		}
		d, ok := ParseDate(cell(r, m.Date), m.Order, year)
		if !ok {
			bad++
			continue
		}
		var amt int64
		got := false
		if a, ok := ParseAmount(cell(r, m.Amount)); ok && m.Amount >= 0 {
			amt, got = a, true
		} else {
			if a, ok := ParseAmount(cell(r, m.Debit)); ok && a != 0 {
				amt, got = -abs(a), true
			}
			if a, ok := ParseAmount(cell(r, m.Credit)); ok && a != 0 {
				amt, got = abs(a), true
			}
		}
		if !got {
			bad++
			continue
		}
		if m.Flip {
			amt = -amt
		}
		desc := cell(r, m.Desc)
		if desc == "" { // no description column: the other text cells
			var parts []string
			for i, v := range r {
				if i != m.Date && i != m.Amount && i != m.Debit && i != m.Credit && strings.TrimSpace(v) != "" {
					if _, isNum := ParseAmount(v); !isNum {
						parts = append(parts, strings.TrimSpace(v))
					}
				}
			}
			desc = strings.Join(parts, " ")
		}
		out = append(out, Txn{Date: d, Desc: clip(desc, 200), Amount: amt, Account: m.Account})
	}
	return out, bad
}

func abs(a int64) int64 {
	if a < 0 {
		return -a
	}
	return a
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// ---------------------------------------------------------------- OFX / QFX

var (
	ofxTxn   = regexp.MustCompile(`(?is)<STMTTRN>(.*?)(</STMTTRN>|<STMTTRN>|</BANKTRANLIST>)`)
	ofxField = func(block, tag string) string {
		re := regexp.MustCompile(`(?is)<` + tag + `>([^<\r\n]*)`)
		if m := re.FindStringSubmatch(block); m != nil {
			return strings.TrimSpace(m[1])
		}
		return ""
	}
)

// ParseOFX reads an OFX or QFX (Quicken) download.
func ParseOFX(data []byte) ([]Txn, int) {
	var out []Txn
	bad := 0
	for _, m := range ofxTxn.FindAllStringSubmatch(string(data), maxRows) {
		b := m[1]
		dt := ofxField(b, "DTPOSTED")
		amt, ok := ParseAmount(ofxField(b, "TRNAMT"))
		if len(dt) < 8 || !ok {
			bad++
			continue
		}
		d, ok := ParseDate(dt[:4]+"-"+dt[4:6]+"-"+dt[6:8], "", 0)
		if !ok {
			bad++
			continue
		}
		desc := ofxField(b, "NAME")
		if memo := ofxField(b, "MEMO"); memo != "" && !strings.Contains(desc, memo) {
			desc = strings.TrimSpace(desc + " " + memo)
		}
		out = append(out, Txn{Date: d, Desc: clip(desc, 200), Amount: amt})
	}
	return out, bad
}

// LooksOFX: an OFX/QFX file.
func LooksOFX(data []byte) bool {
	head := strings.ToUpper(string(data[:min(len(data), 2000)]))
	return strings.Contains(head, "OFXHEADER") || strings.Contains(head, "<OFX>")
}

// ---------------------------------------------------------------- statements (PDF text)

var (
	stmtLine   = regexp.MustCompile(`^\s*((?:\d{1,2}[/.-]\d{1,2}(?:[/.-]\d{2,4})?)|(?:\d{4}-\d{2}-\d{2})|(?:(?i)[a-z]{3}\.?\s+\d{1,2}(?:,?\s+\d{4})?)|(?:\d{1,2}\s+(?i)[a-z]{3}(?:\s+\d{2,4})?))\s+(.+?)\s+(\(?-?[$€£]?\s?-?\d{1,3}(?:[,.' ]\d{3})*[.,]\d{2}\)?(?:\s?(?:CR|DR|-))?)(?:\s+-?[$€£]?\d{1,3}(?:[,.' ]\d{3})*[.,]\d{2}(?:\s?CR)?)?\s*$`)
	secondDate = regexp.MustCompile(`^((?:\d{1,2}[/.-]\d{1,2}(?:[/.-]\d{2,4})?)|(?:(?i)[a-z]{3}\.?\s+\d{1,2}))\s+`)
	yearRe     = regexp.MustCompile(`\b(19[9]\d|20[0-9]\d)\b`)
	skipLine   = regexp.MustCompile(`(?i)(previous|new|opening|closing|beginning|ending|statement)\s+balance|balance (forward|brought)|total|minimum payment|payment due|credit limit|available credit|interest charged|annual percentage|page \d`)
)

// ParseStatement finds transaction lines in a statement's text: a date, a
// description and an amount (then, sometimes, a running balance, which is
// skipped). Amounts are as printed: on a card statement purchases are
// usually positive, so the caller may flip them.
func ParseStatement(text string, year int) ([]Txn, int) {
	if y := yearRe.FindAllString(text[:min(len(text), 6000)], -1); len(y) > 0 && year == 0 {
		year, _ = strconv.Atoi(y[len(y)-1])
	}
	if year == 0 {
		year = time.Now().Year()
	}
	var dates []string
	lines := strings.Split(strings.ReplaceAll(text, "\f", "\n"), "\n")
	for _, l := range lines {
		if m := stmtLine.FindStringSubmatch(l); m != nil {
			dates = append(dates, m[1])
		}
	}
	order := GuessOrder(dates)
	var out []Txn
	skipped := 0
	for _, l := range lines {
		m := stmtLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		desc := strings.TrimSpace(m[2])
		if skipLine.MatchString(desc) {
			skipped++
			continue
		}
		desc = secondDate.ReplaceAllString(desc, "") // a posting date after the transaction date
		d, ok := ParseDate(m[1], order, year)
		amt, ok2 := ParseAmount(m[3])
		if !ok || !ok2 || desc == "" {
			skipped++
			continue
		}
		out = append(out, Txn{Date: d, Desc: clip(desc, 200), Amount: amt})
	}
	return out, skipped
}

// ---------------------------------------------------------------- receipts

var (
	totalRe   = regexp.MustCompile(`(?i)\b(grand\s+total|total\s+due|amount\s+due|balance\s+due|total|amount\s+paid|total\s+a\s+pagar|gesamt|montant\s+total)\b[^0-9\n]{0,20}(-?[$€£]?\s?\d{1,3}(?:[,.' ]\d{3})*[.,]\d{2})`)
	subtotal  = regexp.MustCompile(`(?i)sub\s*-?\s*total|tax|tip`)
	anyDateRe = regexp.MustCompile(`(?i)\b(\d{4}-\d{2}-\d{2}|\d{1,2}[/.-]\d{1,2}[/.-]\d{2,4}|[a-z]{3}\.?\s+\d{1,2},?\s+\d{4}|\d{1,2}\s+[a-z]{3}\.?\s+\d{4})\b`)
)

// ParseReceipt reads a receipt's or invoice's text: who, when, how much.
// ok is false when it can't find a total.
func ParseReceipt(text string) (Txn, bool) {
	var t Txn
	var best int64 = -1
	for _, l := range strings.Split(text, "\n") {
		if subtotal.MatchString(l) && !regexp.MustCompile(`(?i)total\s+(due|tax incl)`).MatchString(l) {
			continue
		}
		for _, m := range totalRe.FindAllStringSubmatch(l, -1) {
			if a, ok := ParseAmount(m[2]); ok && abs(a) > best {
				best = abs(a)
			}
		}
	}
	if best <= 0 {
		return t, false
	}
	t.Amount = -best
	if m := anyDateRe.FindString(text); m != "" {
		if d, ok := ParseDate(m, GuessOrder([]string{m}), time.Now().Year()); ok {
			t.Date = d
		}
	}
	for _, l := range strings.Split(text, "\n") {
		l = strings.Trim(strings.TrimSpace(l), "#*-=|")
		if len([]rune(l)) >= 3 && !anyDateRe.MatchString(l) && !strings.ContainsAny(l, "0123456789") {
			t.Desc = clip(l, 120)
			break
		}
	}
	if t.Desc == "" {
		t.Desc = "Receipt"
	}
	return t, true
}
