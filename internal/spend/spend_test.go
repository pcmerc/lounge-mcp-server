package spend

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAmountsAndDates(t *testing.T) {
	for in, want := range map[string]int64{"$1,234.56": 123456, "-12.00": -1200, "(12.00)": -1200, "1.234,56": 123456, "12.00 CR": 1200,
		"45.10-": -4510, "−7.5": -750, "€ 3,50": 350, "1 234.56": 123456, "100": 10000, "12.00 DR": -1200} {
		if got, ok := ParseAmount(in); !ok || got != want {
			t.Errorf("%q: %d %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "abc", "12/05/2026", "Total"} {
		if _, ok := ParseAmount(bad); ok {
			t.Errorf("%q read as an amount", bad)
		}
	}
	for in, want := range map[string]string{"2026-03-05": "2026-03-05", "03/05/2026": "2026-03-05", "Mar 5, 2026": "2026-03-05", "05 Mar 2026": "2026-03-05", "45992": "2025-12-01", "3/5": "2026-03-05"} {
		if got, ok := ParseDate(in, "mdy", 2026); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	if got, _ := ParseDate("05/03/2026", "dmy", 0); got != "2026-03-05" {
		t.Error(got)
	}
	if GuessOrder([]string{"25/03/2026", "01/04/2026"}) != "dmy" || GuessOrder([]string{"03/25/2026"}) != "mdy" {
		t.Error("order")
	}
	if _, ok := ParseDate("02/30/2026", "mdy", 0); ok {
		t.Error("Feb 30")
	}
}

func TestCSV(t *testing.T) {
	csv := "Account summary,,\nAccount,1234,\n\nPosting Date,Description,Amount,Balance\n03/01/2026,\"SAFEWAY #1234 SAN JOSE\",-54.20,1000.00\n03/02/2026,PAYROLL ACME,\"2,500.00\",3500\n03/03/2026,junk,abc,1\n"
	tb, err := ParseCSV([]byte(csv))
	if err != nil || len(tb.Header) != 4 || len(tb.Rows) != 3 {
		t.Fatalf("%+v %v", tb, err)
	}
	m := GuessMapping(tb.Header)
	if m.Date != 0 || m.Desc != 1 || m.Amount != 2 {
		t.Fatalf("%+v", m)
	}
	m.Order = ""
	txns, bad := tb.Apply(m, 2026)
	if len(txns) != 2 || bad != 1 || txns[0].Amount != -5420 || txns[1].Amount != 250000 || txns[0].Date != "2026-03-01" {
		t.Fatalf("%+v %d", txns, bad)
	}
	// Debit and credit columns, semicolons, day first.
	eu := "Datum;Verwendungszweck;Soll;Haben\n25.03.2026;REWE Markt;12,50;\n26.03.2026;Gehalt;;1.800,00\n"
	tb, _ = ParseCSV([]byte(eu))
	m = GuessMapping(tb.Header)
	m.Order = ""
	txns, _ = tb.Apply(m, 2026)
	if len(txns) != 2 || txns[0].Amount != -1250 || txns[1].Amount != 180000 || txns[0].Date != "2026-03-25" {
		t.Fatalf("%+v %+v", m, txns)
	}
	// A spreadsheet's text, with an Excel date.
	tb, _ = ParseSheet("Sheet: Export\nDate\tPayee\tAmount\n46082\tNetflix\t-15.49\n")
	m = GuessMapping(tb.Header)
	txns, _ = tb.Apply(m, 2026)
	if len(txns) != 1 || txns[0].Date != "2026-03-01" || txns[0].Desc != "Netflix" {
		t.Fatalf("%+v", txns)
	}
}

func TestOFXStatementReceipt(t *testing.T) {
	ofx := "OFXHEADER:100\n<OFX><BANKTRANLIST><STMTTRN><TRNTYPE>DEBIT<DTPOSTED>20260305120000<TRNAMT>-42.10<NAME>SHELL OIL<MEMO>PUMP 4</STMTTRN><STMTTRN><DTPOSTED>20260306<TRNAMT>100.00<NAME>REFUND</STMTTRN></BANKTRANLIST></OFX>"
	if !LooksOFX([]byte(ofx)) {
		t.Fatal("not OFX")
	}
	txns, bad := ParseOFX([]byte(ofx))
	if len(txns) != 2 || bad != 0 || txns[0].Amount != -4210 || txns[0].Desc != "SHELL OIL PUMP 4" || txns[1].Date != "2026-03-06" {
		t.Fatalf("%+v", txns)
	}
	stmt := `ACME BANK VISA  Statement period: 02/10/2026 - 03/09/2026
Previous Balance                         1,000.00
02/12  02/13  TRADER JOE'S #123 SAN JOSE CA      45.67
02/15  NETFLIX.COM                                15.49
Feb 20  PAYMENT THANK YOU                      500.00 CR
03/01  AMAZON MKTPLACE  AMZN.COM/BILL WA       1,234.50   2,000.00
Total fees charged this period                  0.00
New Balance                                     795.16`
	txns, _ = ParseStatement(stmt, 0)
	if len(txns) != 4 || txns[0].Desc != "TRADER JOE'S #123 SAN JOSE CA" || txns[0].Amount != 4567 || txns[0].Date != "2026-02-12" ||
		txns[2].Amount != 50000 || txns[3].Amount != 123450 {
		t.Fatalf("%+v", txns)
	}
	r, ok := ParseReceipt("BLUE BOTTLE COFFEE\n123 Main St\n03/04/2026 08:15\nLatte 5.50\nSubtotal 5.50\nTax 0.50\nTOTAL $6.00\n")
	if !ok || r.Amount != -600 || r.Date != "2026-03-04" || r.Desc != "BLUE BOTTLE COFFEE" {
		t.Fatalf("%+v", r)
	}
	if _, ok := ParseReceipt("hello there"); ok {
		t.Fatal("a receipt without a total")
	}
}

func TestRulesRecurringForecast(t *testing.T) {
	if Merchant("SAFEWAY #1234 SAN JOSE CA 05/12") != "safeway san jose" || Merchant("POS PURCHASE NETFLIX.COM 866-579") != "netflix com" {
		t.Fatal(Merchant("SAFEWAY #1234 SAN JOSE CA 05/12"), Merchant("POS PURCHASE NETFLIX.COM 866-579"))
	}
	var txns []Txn
	add := func(d, desc string, amt int64) { txns = append(txns, Txn{Date: d, Desc: desc, Amount: amt}) }
	// A year of history: rent, Netflix, payroll, groceries; insurance once a year.
	for m := 1; m <= 12; m++ {
		mo := fmt.Sprintf("2025-%02d", m)
		add(mo+"-01", "RENT ACME APTS", -200000)
		add(mo+"-15", "NETFLIX.COM", -1549)
		add(mo+"-28", "PAYROLL ACME", 500000)
		add(mo+"-05", "SAFEWAY #1", -30000)
		add(mo+"-19", "SAFEWAY #2", -int64(20000+m*1000))
	}
	add("2025-12-20", "BEST BUY", -90000) // holiday shopping
	add("2025-01-10", "STATE FARM INSURANCE", -120000)
	add("2026-01-01", "RENT ACME APTS", -200000)
	add("2026-01-10", "STATE FARM INSURANCE", -120000)
	add("2026-01-15", "NETFLIX.COM", -1549)
	add("2026-01-28", "PAYROLL ACME", 500000)
	rules := []Rule{{Match: "safeway", Category: "Groceries"}, {Match: "rent", Category: "Housing"}, {Match: "netflix", Category: "Subscriptions"},
		{Match: "payroll", Category: "Income", Sign: "in"}, {Match: "insurance", Category: "Insurance"}, {Match: "best buy", Category: "Shopping"}}
	if n := ApplyRules(txns, rules); n != len(txns) {
		t.Fatalf("sorted %d of %d", n, len(txns))
	}
	txns[0].Category, txns[0].How = "Other", "you"
	ApplyRules(txns, rules)
	if txns[0].Category != "Other" {
		t.Fatal("a rule overrode a choice made by hand")
	}
	txns[0].Category, txns[0].How = "Housing", "rule"
	mt := Monthly(txns)
	if len(mt) != 13 || mt[0].ByCategory["Housing"] != 200000 || mt[0].Income != 500000 || mt[0].ByCategory["Insurance"] != 120000 {
		t.Fatalf("%+v", mt[0])
	}
	rec := FindRecurring(txns)
	found := map[string]string{}
	for _, r := range rec {
		found[r.Merchant] = r.Every
	}
	if found["rent acme apts"] != "month" || found["netflix com"] != "month" || found["payroll acme"] != "month" || found["state farm insurance"] != "year" || found["best buy"] != "" {
		t.Fatalf("%+v", rec)
	}
	asOf := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	fc := Forecast(txns, rec, map[string]int64{"Groceries": 50000}, asOf, 3)
	if len(fc) != 3 || fc[0].Month != "2026-02" {
		t.Fatalf("%+v", fc)
	}
	get := func(fm ForecastMonth, c string) Projection {
		for _, p := range fm.Categories {
			if p.Category == c {
				return p
			}
		}
		return Projection{}
	}
	if p := get(fc[0], "Housing"); p.Recurring != 200000 {
		t.Fatalf("housing %+v", p)
	}
	if p := get(fc[0], "Insurance"); p.Recurring != 0 {
		t.Fatalf("insurance in February %+v", p)
	}
	if p := get(fc[0], "Groceries"); p.Typical == 0 || p.Budget == nil || *p.Budget != 50000 || p.LastYear == nil {
		t.Fatalf("groceries %+v", p)
	}
	if fc[0].Income < 500000 {
		t.Fatalf("income %d", fc[0].Income)
	}
	// Holidays: December's forecast leans on last December's shopping.
	fcDec := Forecast(txns, rec, nil, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), 1)
	if p := get(fcDec[0], "Shopping"); p.Typical < 30000 {
		t.Fatalf("seasonal %+v", fcDec[0])
	}
	if strings.TrimSpace(Cents(-123456)) != "-1234.56" {
		t.Fatal(Cents(-123456))
	}
}
