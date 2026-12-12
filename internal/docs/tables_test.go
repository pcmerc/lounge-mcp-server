package docs

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range files {
		w, _ := zw.Create(name)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("w.Write: %v", err)
		}
	}
	zw.Close()
	return b.Bytes()
}

func TestTablesCSV(t *testing.T) {
	csv := "\ufeffDate,Category,Amount\n2024-01-03,Food,\"1,234.50\"\n2024-01-09,Rent,1200\n\n2024-02-01,Food,$15.25\n2024-02-02,Travel,(20)\n"
	ts, err := Tables("spend.csv", []byte(csv))
	if err != nil || len(ts) != 1 {
		t.Fatal(err)
	}
	tb := ts[0]
	if strings.Join(tb.Columns, "|") != "Date|Category|Amount" || len(tb.Rows) != 4 {
		t.Fatalf("%+v", tb)
	}
	res, err := tb.Run(Query{GroupBy: []string{"category"}, Aggregate: []Aggregate{{Fn: "sum", Column: "amount"}, {Fn: "count"}}, OrderBy: []Order{{Column: "sum(amount)", Desc: true}}})
	if err != nil {
		t.Fatal(err)
	}
	got := TSV(res.Columns, res.Rows)
	want := "category\tsum(amount)\tcount\nFood\t1249.75\t2\nRent\t1200\t1\nTravel\t-20\t1\n"
	if got != want {
		t.Fatalf("got\n%s", got)
	}
	res, _ = tb.Run(Query{Where: []Condition{{Column: "Date", Op: ">=", Value: "2024-02-01"}, {Column: "Amount", Op: ">", Value: "0"}}, Select: []string{"Category"}})
	if len(res.Rows) != 1 || res.Rows[0][0] != "Food" || res.Matched != 1 {
		t.Fatalf("where: %+v", res)
	}
	if _, err := tb.Run(Query{Where: []Condition{{Column: "nope", Op: "=", Value: "1"}}}); err == nil || !strings.Contains(err.Error(), "Date, Category, Amount") {
		t.Fatalf("unknown column: %v", err)
	}
	if _, err := tb.Run(Query{Where: []Condition{{Column: "Date", Op: "LIKE '%'; DROP", Value: "1"}}}); err == nil {
		t.Fatal("an unknown operator ran")
	}
	if res, _ := tb.Run(Query{Aggregate: []Aggregate{{Fn: "avg", Column: "Amount"}, {Fn: "max", Column: "Amount"}}}); TSV(res.Columns, res.Rows) != "avg(Amount)\tmax(Amount)\n607.4375\t1234.5\n" {
		t.Fatalf("totals: %v", res.Rows)
	}
	// Semicolons (European) and tabs.
	if ts, _ := Tables("eu.csv", []byte("Name;Betrag\nA;1.234,50\n")); len(ts) != 1 || ts[0].Columns[1] != "Betrag" {
		t.Fatalf("semicolons: %+v", ts)
	} else if f, ok := Number(ts[0].Rows[0][1]); !ok || f != 1234.5 {
		t.Fatalf("european number: %v", f)
	}
}

func TestNumber(t *testing.T) {
	for s, want := range map[string]float64{"12": 12, "-3.5": -3.5, "1,234": 1234, "$1,234.56": 1234.56, "(15)": -15, "45%": 45, "€ 9,99": 9.99, "1.234.567,8": 1234567.8, "1e3": 1000} {
		if f, ok := Number(s); !ok || f != want {
			t.Errorf("%q: %v %v", s, f, ok)
		}
	}
	for _, s := range []string{"", "abc", "12 apples", "2024-01-03", "NaN", "Inf"} {
		if f, ok := Number(s); ok {
			t.Errorf("%q read as %v", s, f)
		}
	}
}

func TestTablesXLSX(t *testing.T) {
	x := zipOf(t, map[string]string{
		"xl/workbook.xml":      `<workbook><sheets><sheet name="Budget"/></sheets></workbook>`,
		"xl/sharedStrings.xml": `<sst><si><t>Item</t></si><si><t>Cost</t></si><si><t>Note</t></si><si><t>Paint</t></si><si><t>Rent</t></si><si><t>late</t></si></sst>`,
		// Row 3 skips column B: the note must land in C, not B.
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c></row>
<row r="2"><c r="A2" t="s"><v>3</v></c><c r="B2"><v>40</v></c></row>
<row r="3"><c r="A3" t="s"><v>4</v></c><c r="C3" t="s"><v>5</v></c></row>
</sheetData></worksheet>`,
	})
	ts, err := Tables("b.xlsx", x)
	if err != nil || len(ts) != 1 || ts[0].Name != "Budget" {
		t.Fatalf("%v %+v", err, ts)
	}
	if r := ts[0].Rows[1]; r[0] != "Rent" || r[1] != "" || r[2] != "late" {
		t.Fatalf("cells moved: %q", r)
	}
	if !strings.Contains(ts[0].Describe(2), "Cost (number, 1 filled)") {
		t.Fatal(ts[0].Describe(2))
	}
}

func TestTablesDOCX(t *testing.T) {
	d := zipOf(t, map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Intro</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Name</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Score</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>Ann</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>9</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`})
	ts, err := Tables("r.docx", d)
	if err != nil || len(ts) != 1 || ts[0].Columns[1] != "Score" || ts[0].Rows[0][0] != "Ann" {
		t.Fatalf("%v %+v", err, ts)
	}
	if _, err := Tables("notes.txt", []byte("hi")); err != ErrNoTables {
		t.Fatal(err)
	}
	if _, err := Tables("bad.xlsx", []byte("not a zip")); err == nil {
		t.Fatal("garbage read")
	}
}

func TestCompare(t *testing.T) {
	a := "Lease agreement\n\nRent is 1200 dollars a month.\nPets are not allowed.\nThe deposit is one month."
	b := "Lease agreement\n\nRent is 1350 dollars a month.\nThe deposit is one month.\nParking space 4 is included."
	ch := Compare(a, b)
	kinds := []string{}
	for _, c := range ch {
		kinds = append(kinds, c.Kind)
	}
	if strings.Join(kinds, ",") != "changed,removed,added" {
		t.Fatalf("%v", ch)
	}
	if d := WordDiff(ch[0].A, ch[0].B); d != "Rent is [-1200-] {+1350+} dollars a month." {
		t.Fatal(d)
	}
	if len(Compare(a, a)) != 0 {
		t.Fatal("same text differs")
	}
}
