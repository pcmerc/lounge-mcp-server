// Package spend turns bank and card exports, statements and receipts into
// transactions, sorts them into categories, and works out monthly totals,
// recurring bills and a forecast. It holds no state and does no I/O: the
// chat package keeps the (encrypted) data and calls in here.
package spend

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Txn is one transaction. Amount is in cents: negative is money out
// (spending), positive is money in (income, refunds).
type Txn struct {
	ID       string `json:"id"`
	Date     string `json:"date"` // YYYY-MM-DD
	Desc     string `json:"desc"`
	Amount   int64  `json:"amount"`
	Category string `json:"category,omitempty"`
	How      string `json:"how,omitempty"`    // rule, model, you; "" = not sorted yet
	Unsure   bool   `json:"unsure,omitempty"` // the model wasn't sure: needs you
	Account  string `json:"account,omitempty"`
	Import   string `json:"import,omitempty"` // which import it came from
	Note     string `json:"note,omitempty"`
}

// Month is the month (YYYY-MM) of a transaction.
func (t Txn) Month() string {
	if len(t.Date) >= 7 {
		return t.Date[:7]
	}
	return ""
}

// Key identifies a transaction for spotting duplicates across imports.
func (t Txn) Key() string {
	h := sha256.Sum256([]byte(t.Date + "|" + strconv.FormatInt(t.Amount, 10) + "|" + Merchant(t.Desc) + "|" + strings.ToLower(t.Account)))
	return hex.EncodeToString(h[:12])
}

// DefaultCategories is where a new spending record starts.
var DefaultCategories = []string{
	"Groceries", "Dining", "Housing", "Utilities", "Transport", "Fuel", "Shopping", "Subscriptions",
	"Health", "Insurance", "Entertainment", "Travel", "Education", "Gifts & donations", "Fees & interest",
	"Income", "Transfers", "Other",
}

// NotSpending: categories left out of spending totals (money moving
// between your own accounts, and income).
var NotSpending = map[string]bool{"Transfers": true, "Income": true}

// ---------------------------------------------------------------- merchants and rules

var (
	merchantNoise = regexp.MustCompile(`[0-9#*_/\\.:]+`)
	spaces        = regexp.MustCompile(`\s+`)
	cardWords     = map[string]bool{"pos": true, "purchase": true, "debit": true, "card": true, "visa": true, "mastercard": true, "ach": true, "recurring": true, "payment": false, "sq": true, "tst": true, "pp": true, "online": true, "web": true}
)

// Merchant is a description boiled down to its first few telling words:
// "SAFEWAY #1234 SAN JOSE CA 05/12" → "safeway san jose".
func Merchant(desc string) string {
	d := strings.ToLower(desc)
	d = merchantNoise.ReplaceAllString(d, " ")
	var words []string
	for _, w := range strings.Fields(d) {
		w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '&' })
		if len(w) < 2 || cardWords[w] {
			continue
		}
		words = append(words, w)
		if len(words) == 3 {
			break
		}
	}
	return strings.Join(words, " ")
}

// Rule: transactions whose description contains Match (ignoring case) go
// in Category. Sign limits it to money out ("out") or in ("in").
type Rule struct {
	Match    string `json:"match"`
	Category string `json:"category"`
	Sign     string `json:"sign,omitempty"`
}

// Matches says whether a rule applies to a transaction.
func (r Rule) Matches(t Txn) bool {
	m := strings.ToLower(strings.TrimSpace(r.Match))
	if m == "" {
		return false
	}
	if (r.Sign == "out" && t.Amount >= 0) || (r.Sign == "in" && t.Amount <= 0) {
		return false
	}
	d := strings.ToLower(t.Desc)
	return strings.Contains(d, m) || strings.Contains(Merchant(t.Desc), m)
}

// ApplyRules sorts the transactions no one has sorted by hand: the first
// rule that matches wins. It returns how many it sorted.
func ApplyRules(txns []Txn, rules []Rule) int {
	n := 0
	for i := range txns {
		t := &txns[i]
		if t.How == "you" {
			continue
		}
		for _, r := range rules {
			if r.Matches(*t) {
				if t.Category != r.Category || t.How != "rule" {
					n++
				}
				t.Category, t.How, t.Unsure = r.Category, "rule", false
				break
			}
		}
	}
	return n
}

// ---------------------------------------------------------------- money and dates

var amountRe = regexp.MustCompile(`^\(?[-+−]?\s*[$€£¥]?\s*[-+−]?\d[\d,.\x{00a0}' ]*\)?\s*(CR|DR|cr|dr|-)?$`)

// ParseAmount reads "$1,234.56", "-12.00", "(12.00)", "1.234,56", "12.00 CR"
// into cents.
func ParseAmount(s string) (int64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, " ", " "))
	if s == "" || !amountRe.MatchString(s) {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = strings.Trim(s, "()")
	}
	up := strings.ToUpper(s)
	switch {
	case strings.HasSuffix(up, "CR"):
		s = strings.TrimSpace(s[:len(s)-2])
	case strings.HasSuffix(up, "DR"):
		neg = true
		s = strings.TrimSpace(s[:len(s)-2])
	case strings.HasSuffix(s, "-"):
		neg = true
		s = strings.TrimSpace(s[:len(s)-1])
	}
	s = strings.NewReplacer("$", "", "€", "", "£", "", "¥", "", " ", "", "'", "", "−", "-", "+", "").Replace(s)
	if strings.HasPrefix(s, "-") {
		neg = !neg
		s = s[1:]
	}
	// The decimal separator is the last . or , with 1–2 digits after it.
	dec := -1
	if i := strings.LastIndexAny(s, ".,"); i >= 0 && len(s)-i-1 <= 2 && len(s)-i-1 >= 1 {
		dec = i
	}
	whole, frac := s, ""
	if dec >= 0 {
		whole, frac = s[:dec], s[dec+1:]
	}
	whole = strings.NewReplacer(",", "", ".", "").Replace(whole)
	if whole == "" {
		whole = "0"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1e12 {
		return 0, false
	}
	for len(frac) < 2 {
		frac += "0"
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, false
	}
	c := w*100 + f
	if neg {
		c = -c
	}
	return c, true
}

// Cents writes cents as "1234.56" (with a minus for money out).
func Cents(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

var months = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "sept": 9, "oct": 10, "nov": 11, "dec": 12,
	"ene": 1, "abr": 4, "ago": 8, "dic": 12, "janv": 1, "févr": 2, "mars": 3, "avr": 4, "mai": 5, "juin": 6, "juil": 7, "août": 8, "déc": 12, "mär": 3, "okt": 10, "dez": 12}

var (
	isoDate   = regexp.MustCompile(`^(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})`)
	numDate   = regexp.MustCompile(`^(\d{1,2})[-/.](\d{1,2})(?:[-/.](\d{2,4}))?$`)
	nameDate1 = regexp.MustCompile(`^(?i)([a-zéû]{3,5})\.?\s+(\d{1,2}),?(?:\s+(\d{2,4}))?$`)     // Jan 5, 2026
	nameDate2 = regexp.MustCompile(`^(?i)(\d{1,2})[\s-]+([a-zéû]{3,5})\.?(?:[\s-]+(\d{2,4}))?$`) // 05 Jan 2026
)

// ParseDate reads a date. order is "mdy" or "dmy" for dates like 05/06/2026;
// year is used when the date has none.
func ParseDate(s, order string, year int) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && n > 20000 && n < 80000 { // an Excel serial date
		d := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(n))
		return d.Format("2006-01-02"), true
	}
	mk := func(y, m, d int) (string, bool) {
		if y < 100 {
			y += 2000
		}
		if m < 1 || m > 12 || d < 1 || d > 31 || y < 1990 || y > 2100 {
			return "", false
		}
		t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
		if t.Day() != d {
			return "", false
		}
		return t.Format("2006-01-02"), true
	}
	if m := isoDate.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		return mk(y, mo, d)
	}
	head := strings.Fields(s)
	if len(head) > 0 {
		if m := numDate.FindStringSubmatch(head[0]); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			y := year
			if m[3] != "" {
				y, _ = strconv.Atoi(m[3])
			}
			if order == "dmy" {
				return mk(y, b, a)
			}
			return mk(y, a, b)
		}
	}
	for _, re := range []*regexp.Regexp{nameDate1, nameDate2} {
		if m := re.FindStringSubmatch(s); m != nil {
			mon, day := m[1], m[2]
			if re == nameDate2 {
				mon, day = m[2], m[1]
			}
			mo := months[strings.ToLower(mon)]
			if mo == 0 && len(mon) > 3 {
				mo = months[strings.ToLower(mon[:3])]
			}
			d, _ := strconv.Atoi(day)
			y := year
			if m[3] != "" {
				y, _ = strconv.Atoi(m[3])
			}
			if mo > 0 {
				return mk(y, mo, d)
			}
		}
	}
	return "", false
}

// GuessOrder looks at dates like 05/06 and says whether they're month first
// (mdy) or day first (dmy): a first number over 12 means day first.
func GuessOrder(values []string) string {
	mdy, dmy := 0, 0
	for _, v := range values {
		if m := numDate.FindStringSubmatch(strings.Fields(v + " ")[0]); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			if a > 12 && b <= 12 {
				dmy++
			}
			if b > 12 && a <= 12 {
				mdy++
			}
		}
	}
	if dmy > mdy {
		return "dmy"
	}
	return "mdy"
}

// ---------------------------------------------------------------- reports

// MonthTotals is one month's money in and out.
type MonthTotals struct {
	Month      string           `json:"month"`
	ByCategory map[string]int64 `json:"by_category"` // spending as positive cents (refunds lower it)
	Spending   int64            `json:"spending"`
	Income     int64            `json:"income"`
	Count      int              `json:"count"`
}

// Monthly totals, oldest first.
func Monthly(txns []Txn) []MonthTotals {
	by := map[string]*MonthTotals{}
	for _, t := range txns {
		m := t.Month()
		if m == "" {
			continue
		}
		mt, ok := by[m]
		if !ok {
			mt = &MonthTotals{Month: m, ByCategory: map[string]int64{}}
			by[m] = mt
		}
		mt.Count++
		cat := t.Category
		if cat == "" {
			cat = "Uncategorized"
		}
		switch {
		case cat == "Income" || (t.Amount > 0 && cat == "Uncategorized"):
			mt.Income += t.Amount
		case NotSpending[cat]:
		default:
			mt.ByCategory[cat] -= t.Amount
			mt.Spending -= t.Amount
		}
	}
	out := make([]MonthTotals, 0, len(by))
	for _, mt := range by {
		out = append(out, *mt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Month < out[j].Month })
	return out
}

// Recurring is a bill or income that comes on a schedule.
type Recurring struct {
	Merchant string `json:"merchant"`
	Desc     string `json:"desc"`
	Category string `json:"category,omitempty"`
	Amount   int64  `json:"amount"` // typical amount (cents, signed)
	Every    string `json:"every"`  // week, month, year
	Last     string `json:"last"`
	Next     string `json:"next"`
	Count    int    `json:"count"`
}

// FindRecurring finds charges and income from the same merchant, for about
// the same amount, a week, a month or a year apart.
func FindRecurring(txns []Txn) []Recurring {
	groups := map[string][]Txn{}
	for _, t := range txns {
		if NotSpending[t.Category] && t.Category != "Income" {
			continue
		}
		k := Merchant(t.Desc)
		if k == "" {
			continue
		}
		sign := "out"
		if t.Amount > 0 {
			sign = "in"
		}
		groups[k+"|"+sign] = append(groups[k+"|"+sign], t)
	}
	var out []Recurring
	for k, g := range groups {
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool { return g[i].Date < g[j].Date })
		med := median(g)
		var near []Txn
		for _, t := range g {
			if math.Abs(float64(t.Amount-med)) <= math.Abs(float64(med))*0.15+100 {
				near = append(near, t)
			}
		}
		if len(near) < 2 {
			continue
		}
		var gaps []float64
		for i := 1; i < len(near); i++ {
			a, _ := time.Parse("2006-01-02", near[i-1].Date)
			b, _ := time.Parse("2006-01-02", near[i].Date)
			gaps = append(gaps, b.Sub(a).Hours()/24)
		}
		every := ""
		switch g := medianF(gaps); {
		case len(near) >= 4 && g >= 6 && g <= 8:
			every = "week"
		case len(near) >= 3 && g >= 26 && g <= 35:
			every = "month"
		case g >= 350 && g <= 380:
			every = "year"
		}
		if every == "" || !steady(gaps, every) {
			continue
		}
		last := near[len(near)-1]
		lt, _ := time.Parse("2006-01-02", last.Date)
		next := map[string]time.Time{"week": lt.AddDate(0, 0, 7), "month": lt.AddDate(0, 1, 0), "year": lt.AddDate(1, 0, 0)}[every]
		out = append(out, Recurring{Merchant: strings.Split(k, "|")[0], Desc: last.Desc, Category: last.Category, Amount: median(near), Every: every,
			Last: last.Date, Next: next.Format("2006-01-02"), Count: len(near)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Amount < out[j].Amount })
	return out
}

// steady: most gaps fit the schedule (one missed month is allowed).
func steady(gaps []float64, every string) bool {
	lo, hi := map[string]float64{"week": 5, "month": 24, "year": 340}[every], map[string]float64{"week": 9, "month": 38, "year": 390}[every]
	ok := 0
	for _, g := range gaps {
		if (g >= lo && g <= hi) || (every == "month" && g >= 55 && g <= 70) {
			ok++
		}
	}
	return ok*4 >= len(gaps)*3
}

func median(ts []Txn) int64 {
	v := make([]int64, len(ts))
	for i, t := range ts {
		v[i] = t.Amount
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v[len(v)/2]
}

func medianF(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	return c[len(c)/2]
}

// Projection is one category's forecast for one month.
type Projection struct {
	Category  string `json:"category"`
	Recurring int64  `json:"recurring"` // bills on a schedule due that month (positive cents)
	Typical   int64  `json:"typical"`   // everything else, from recent months (and last year)
	Total     int64  `json:"total"`
	LastYear  *int64 `json:"last_year,omitempty"` // that month last year, if known
	Budget    *int64 `json:"budget,omitempty"`
}

// ForecastMonth is a month ahead.
type ForecastMonth struct {
	Month      string       `json:"month"`
	Categories []Projection `json:"categories"`
	Spending   int64        `json:"spending"`
	Income     int64        `json:"income"`
	Budget     int64        `json:"budget,omitempty"`
}

// Forecast projects the next n months after the month of asOf:
//   - recurring bills and income on their schedule;
//   - for the rest, each category's average over the last (up to) 6 full
//     months; when the same month last year is known, it's blended in
//     (60% recent, 40% last year) to catch seasonal spending;
//   - with budgets beside each category.
func Forecast(txns []Txn, rec []Recurring, budgets map[string]int64, asOf time.Time, n int) []ForecastMonth {
	thisMonth := asOf.Format("2006-01")
	// Spending that isn't recurring, per category per month.
	recKeys := map[string]bool{}
	for _, r := range rec {
		recKeys[r.Merchant] = true
	}
	plain := map[string]map[string]int64{} // month → category → cents (positive = spent)
	income := map[string]int64{}
	have := map[string]bool{}
	for _, t := range txns {
		m := t.Month()
		if m == "" || m >= thisMonth {
			continue
		}
		have[m] = true
		if recKeys[Merchant(t.Desc)] {
			continue
		}
		cat := t.Category
		if cat == "" {
			cat = "Uncategorized"
		}
		if cat == "Income" || (t.Amount > 0 && cat == "Uncategorized") {
			income[m] += t.Amount
			continue
		}
		if NotSpending[cat] {
			continue
		}
		if plain[m] == nil {
			plain[m] = map[string]int64{}
		}
		plain[m][cat] -= t.Amount
	}
	// The last (up to) 6 full months with data.
	var recent []string
	for i := 1; i <= 24 && len(recent) < 6; i++ {
		m := asOf.AddDate(0, -i, 0).Format("2006-01")
		if have[m] {
			recent = append(recent, m)
		}
	}
	cats := map[string]bool{}
	for _, m := range recent {
		for c := range plain[m] {
			cats[c] = true
		}
	}
	for c := range budgets {
		cats[c] = true
	}
	for _, r := range rec {
		if r.Amount < 0 {
			c := r.Category
			if c == "" {
				c = "Uncategorized"
			}
			cats[c] = true
		}
	}
	var out []ForecastMonth
	for i := 1; i <= n; i++ {
		start := time.Date(asOf.Year(), asOf.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC)
		month := start.Format("2006-01")
		lastYear := start.AddDate(-1, 0, 0).Format("2006-01")
		fm := ForecastMonth{Month: month}
		dueRec := map[string]int64{}
		var recIncome int64
		for _, r := range rec {
			k := timesIn(r, start)
			if k == 0 {
				continue
			}
			if r.Amount > 0 {
				recIncome += r.Amount * int64(k)
				continue
			}
			c := r.Category
			if c == "" {
				c = "Uncategorized"
			}
			if NotSpending[c] {
				continue
			}
			dueRec[c] += -r.Amount * int64(k)
		}
		names := make([]string, 0, len(cats))
		for c := range cats {
			names = append(names, c)
		}
		sort.Strings(names)
		for _, c := range names {
			var sum int64
			for _, m := range recent {
				sum += plain[m][c]
			}
			typical := int64(0)
			if len(recent) > 0 {
				typical = sum / int64(len(recent))
			}
			p := Projection{Category: c, Recurring: dueRec[c]}
			if have[lastYear] {
				ly := plain[lastYear][c]
				p.LastYear = &ly
				if len(recent) > 0 {
					typical = (typical*6 + ly*4) / 10
				} else {
					typical = ly
				}
			}
			if typical < 0 {
				typical = 0
			}
			p.Typical = typical
			p.Total = p.Recurring + p.Typical
			if b, ok := budgets[c]; ok {
				b := b
				p.Budget = &b
				fm.Budget += b
			}
			if p.Total == 0 && p.Budget == nil {
				continue
			}
			fm.Categories = append(fm.Categories, p)
			fm.Spending += p.Total
		}
		var incSum int64
		for _, m := range recent {
			incSum += income[m]
		}
		fm.Income = recIncome
		if len(recent) > 0 {
			fm.Income += incSum / int64(len(recent))
		}
		out = append(out, fm)
	}
	return out
}

// timesIn: how many times a recurring item comes due in the month starting
// at start.
func timesIn(r Recurring, start time.Time) int {
	next, err := time.Parse("2006-01-02", r.Next)
	if err != nil {
		return 0
	}
	end := start.AddDate(0, 1, 0)
	switch r.Every {
	case "month":
		return 1
	case "year":
		if next.Month() == start.Month() {
			return 1
		}
		return 0
	case "week":
		n := 0
		for d := next; d.Before(end); d = d.AddDate(0, 0, 7) {
			if !d.Before(start) {
				n++
			}
			if n > 6 {
				break
			}
		}
		if n == 0 {
			return 4
		}
		return n
	}
	return 0
}
