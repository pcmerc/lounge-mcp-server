package docs

// Query: a small, safe query language over a Table, for bots: pick columns,
// filter rows, group them, add up, sort and cut. It's interpreted here (no
// SQL, nothing run), with limits on what comes back.

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Condition filters rows.
type Condition struct {
	Column string `json:"column"`
	Op     string `json:"op"` // = != < <= > >= contains not_contains starts_with ends_with empty not_empty
	Value  string `json:"value,omitempty"`
}

// Aggregate is one total.
type Aggregate struct {
	Fn     string `json:"fn"` // count sum avg min max
	Column string `json:"column,omitempty"`
}

// Order sorts the result.
type Order struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// Query is what a bot asks of a table.
type Query struct {
	Select    []string    `json:"select,omitempty"`
	Where     []Condition `json:"where,omitempty"`
	Any       bool        `json:"any,omitempty"` // rows matching any condition (else all)
	GroupBy   []string    `json:"group_by,omitempty"`
	Aggregate []Aggregate `json:"aggregate,omitempty"`
	OrderBy   []Order     `json:"order_by,omitempty"`
	Limit     int         `json:"limit,omitempty"`
}

// Result is a query's answer.
type QueryResult struct {
	Columns []string
	Rows    [][]string
	Matched int // rows matching before grouping
	Total   int // rows in the table
	Cut     bool
}

const MaxQueryRows = 200

var numberRe = regexp.MustCompile(`^[(+-]?[$€£¥]?\s*[0-9][0-9,.' ]*(?:[eE][+-]?[0-9]+)?\s*[$€£¥%]?\)?$`)

// Number reads a cell as a number: 1,234.50, $12, (12) (negative), 12%,
// 1.234,50 (European). ok is false for anything else.
func Number(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 40 || !numberRe.MatchString(s) {
		return 0, false
	}
	neg := strings.HasPrefix(s, "-") || (strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"))
	s = strings.Trim(s, "()+-$€£¥% ")
	s = strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "'", "")
	if i, j := strings.LastIndex(s, ","), strings.LastIndex(s, "."); i > j && len(s)-i != 4 {
		s = strings.ReplaceAll(s, ".", "")  // 1.234,50
		s = strings.Replace(s, ",", ".", 1) //
	} else {
		s = strings.ReplaceAll(s, ",", "")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	if neg {
		f = -f
	}
	return f, true
}

func (t Table) col(name string) (int, error) {
	for i, c := range t.Columns {
		if strings.EqualFold(c, strings.TrimSpace(name)) {
			return i, nil
		}
	}
	return -1, fmt.Errorf("no column %q (the columns: %s)", name, strings.Join(t.Columns, ", "))
}

func match(cell string, c Condition) (bool, error) {
	a, aok := Number(cell)
	b, bok := Number(c.Value)
	num := aok && bok
	lc, lv := strings.ToLower(cell), strings.ToLower(strings.TrimSpace(c.Value))
	switch c.Op {
	case "=", "==", "eq":
		if num {
			return a == b, nil
		}
		return lc == lv, nil
	case "!=", "<>", "ne":
		if num {
			return a != b, nil
		}
		return lc != lv, nil
	case "<", "<=", ">", ">=":
		var cmp int
		if num {
			cmp = compareFloat(a, b)
		} else {
			cmp = strings.Compare(lc, lv) // dates as YYYY-MM-DD compare right
		}
		switch c.Op {
		case "<":
			return cmp < 0, nil
		case "<=":
			return cmp <= 0, nil
		case ">":
			return cmp > 0, nil
		}
		return cmp >= 0, nil
	case "contains":
		return strings.Contains(lc, lv), nil
	case "not_contains":
		return !strings.Contains(lc, lv), nil
	case "starts_with":
		return strings.HasPrefix(lc, lv), nil
	case "ends_with":
		return strings.HasSuffix(lc, lv), nil
	case "empty":
		return strings.TrimSpace(cell) == "", nil
	case "not_empty":
		return strings.TrimSpace(cell) != "", nil
	}
	return false, fmt.Errorf("unknown condition %q", c.Op)
}

func compareFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func fmtNum(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(math.Round(f*1e6)/1e6, 'f', -1, 64)
}

// Run answers a query.
func (t Table) Run(q Query) (QueryResult, error) {
	if len(q.Where) > 20 || len(q.GroupBy) > 5 || len(q.Aggregate) > 10 || len(q.OrderBy) > 5 || len(q.Select) > 50 {
		return QueryResult{}, errors.New("that query is too big")
	}
	res := QueryResult{Total: len(t.Rows)}
	conds := make([]int, len(q.Where))
	for i, c := range q.Where {
		j, err := t.col(c.Column)
		if err != nil {
			return res, err
		}
		conds[i] = j
		if _, err := match("", c); err != nil {
			return res, err
		}
	}
	var rows [][]string
	for _, r := range t.Rows {
		keep := !q.Any || len(q.Where) == 0
		for i, c := range q.Where {
			ok, _ := match(r[conds[i]], c)
			if q.Any && ok {
				keep = true
				break
			}
			if !q.Any && !ok {
				keep = false
				break
			}
		}
		if keep {
			rows = append(rows, r)
		}
	}
	res.Matched = len(rows)

	if len(q.GroupBy) > 0 || len(q.Aggregate) > 0 {
		keys := make([]int, len(q.GroupBy))
		for i, g := range q.GroupBy {
			j, err := t.col(g)
			if err != nil {
				return res, err
			}
			keys[i] = j
		}
		aggs := q.Aggregate
		if len(aggs) == 0 {
			aggs = []Aggregate{{Fn: "count"}}
		}
		aggCols := make([]int, len(aggs))
		for i, a := range aggs {
			switch a.Fn {
			case "count":
				aggCols[i] = -1
				if a.Column != "" {
					j, err := t.col(a.Column)
					if err != nil {
						return res, err
					}
					aggCols[i] = j
				}
			case "sum", "avg", "min", "max":
				j, err := t.col(a.Column)
				if err != nil {
					return res, err
				}
				aggCols[i] = j
			default:
				return res, fmt.Errorf("unknown total %q (count, sum, avg, min, max)", a.Fn)
			}
		}
		type group struct {
			key  []string
			rows [][]string
		}
		var order []string
		groups := map[string]*group{}
		for _, r := range rows {
			k := make([]string, len(keys))
			for i, j := range keys {
				k[i] = r[j]
			}
			id := strings.Join(k, "\x00")
			g, ok := groups[id]
			if !ok {
				g = &group{key: k}
				groups[id] = g
				order = append(order, id)
			}
			g.rows = append(g.rows, r)
		}
		if len(keys) == 0 && len(order) == 0 {
			order = []string{""}
			groups[""] = &group{}
		}
		res.Columns = append([]string(nil), q.GroupBy...)
		for _, a := range aggs {
			name := a.Fn
			if a.Column != "" {
				name += "(" + a.Column + ")"
			}
			res.Columns = append(res.Columns, name)
		}
		for _, id := range order {
			g := groups[id]
			out := append([]string(nil), g.key...)
			for i, a := range aggs {
				out = append(out, aggregate(a.Fn, aggCols[i], g.rows))
			}
			res.Rows = append(res.Rows, out)
		}
	} else {
		cols := make([]int, 0, len(t.Columns))
		if len(q.Select) == 0 {
			for j := range t.Columns {
				cols = append(cols, j)
			}
		} else {
			for _, c := range q.Select {
				j, err := t.col(c)
				if err != nil {
					return res, err
				}
				cols = append(cols, j)
			}
		}
		for _, j := range cols {
			res.Columns = append(res.Columns, t.Columns[j])
		}
		for _, r := range rows {
			out := make([]string, len(cols))
			for i, j := range cols {
				out[i] = r[j]
			}
			res.Rows = append(res.Rows, out)
		}
	}

	if len(q.OrderBy) > 0 {
		idx := make([]int, len(q.OrderBy))
		for i, o := range q.OrderBy {
			idx[i] = -1
			for j, c := range res.Columns {
				if strings.EqualFold(c, strings.TrimSpace(o.Column)) {
					idx[i] = j
				}
			}
			if idx[i] < 0 {
				return res, fmt.Errorf("can't sort by %q: it isn't in the result (%s)", o.Column, strings.Join(res.Columns, ", "))
			}
		}
		sort.SliceStable(res.Rows, func(a, b int) bool {
			for i, o := range q.OrderBy {
				x, y := res.Rows[a][idx[i]], res.Rows[b][idx[i]]
				var c int
				if fx, ok := Number(x); ok {
					if fy, ok := Number(y); ok {
						c = compareFloat(fx, fy)
					} else {
						c = -1
					}
				} else if _, ok := Number(y); ok {
					c = 1
				} else {
					c = strings.Compare(strings.ToLower(x), strings.ToLower(y))
				}
				if c != 0 {
					return (c < 0) != o.Desc
				}
			}
			return false
		})
	}
	limit := q.Limit
	if limit <= 0 || limit > MaxQueryRows {
		limit = MaxQueryRows
	}
	if len(res.Rows) > limit {
		res.Rows, res.Cut = res.Rows[:limit], true
	}
	return res, nil
}

func aggregate(fn string, col int, rows [][]string) string {
	if fn == "count" {
		if col < 0 {
			return strconv.Itoa(len(rows))
		}
		n := 0
		for _, r := range rows {
			if strings.TrimSpace(r[col]) != "" {
				n++
			}
		}
		return strconv.Itoa(n)
	}
	var vals []float64
	for _, r := range rows {
		if f, ok := Number(r[col]); ok {
			vals = append(vals, f)
		}
	}
	if len(vals) == 0 {
		return ""
	}
	switch fn {
	case "sum", "avg":
		s := 0.0
		for _, v := range vals {
			s += v
		}
		if fn == "avg" {
			s /= float64(len(vals))
		}
		return fmtNum(s)
	case "min":
		m := vals[0]
		for _, v := range vals {
			m = math.Min(m, v)
		}
		return fmtNum(m)
	}
	m := vals[0]
	for _, v := range vals {
		m = math.Max(m, v)
	}
	return fmtNum(m)
}

// Describe: a table's columns (with how many cells are numbers) and its
// first rows.
func (t Table) Describe(sample int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Table %q: %d rows, %d columns\n", t.Name, len(t.Rows), len(t.Columns))
	for j, c := range t.Columns {
		nums, filled := 0, 0
		for _, r := range t.Rows {
			if strings.TrimSpace(r[j]) != "" {
				filled++
				if _, ok := Number(r[j]); ok {
					nums++
				}
			}
		}
		kind := "text"
		if filled > 0 && nums*10 >= filled*9 {
			kind = "number"
		}
		fmt.Fprintf(&b, "- %s (%s, %d filled)\n", c, kind, filled)
	}
	if sample > 0 && len(t.Rows) > 0 {
		b.WriteString("First rows:\n")
		b.WriteString(TSV(t.Columns, t.Rows[:min(sample, len(t.Rows))]))
	}
	return b.String()
}

// TSV writes rows as tab-separated lines with a header.
func TSV(cols []string, rows [][]string) string {
	clean := func(s string) string { return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s) }
	var b strings.Builder
	for i, c := range cols {
		if i > 0 {
			b.WriteByte('\t')
		}
		b.WriteString(clean(c))
	}
	b.WriteByte('\n')
	for _, r := range rows {
		for i, c := range r {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(clean(c))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
