package chat

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/spend"
)

func init() { SpendIterations = 1000 } // keep tests fast

func TestSpendingLock(t *testing.T) {
	svc, _ := filesService(t, &scripted{})
	ctx := t.Context()
	if err := svc.SetUpSpending(ctx, "ann", "short"); err == nil {
		t.Fatal("a short passphrase")
	}
	if err := svc.SetUpSpending(ctx, "ann", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if st := svc.GetSpendStatus("ann"); !st.SetUp || !st.Unlocked {
		t.Fatalf("%+v", st)
	}
	if _, err := svc.AddSpendTxn(ctx, "ann", spend.Txn{Date: "2026-03-01", Desc: "SAFEWAY #12 SAN JOSE", Amount: -4520}); err != nil {
		t.Fatal(err)
	}
	// Nothing readable is stored.
	for k, v := range svc.recEntries(recSpend, "ann/") {
		if strings.Contains(v, "SAFEWAY") || strings.Contains(v, "4520") {
			t.Fatalf("%s stored in the clear: %s", k, v)
		}
	}
	kf, _ := svc.recGet(recSpendKey, "ann")
	if strings.Contains(kf, "horse") {
		t.Fatal("the passphrase was stored")
	}
	// Someone else's records can't be opened with ann's key, and moving a
	// record to another place breaks it.
	key, _ := svc.spendKey("ann")
	var month []spend.Txn
	raw, _ := svc.recGet(recSpend, "ann/m/2026-03")
	if err := svc.recPut(ctx, recSpend, "ann/m/2026-04", raw); err != nil {
		t.Fatalf("svc.recPut: %v", err)
	}
	if _, err := svc.spendGet("ann", key, "m/2026-04", &month); err == nil {
		t.Fatal("a record opened in another place")
	}
	if err := svc.recDel(ctx, recSpend, "ann/m/2026-04"); err != nil {
		t.Fatalf("svc.recDel: %v", err)
	}
	svc.LockSpending("ann")
	if _, _, err := svc.SpendData("ann"); err != ErrSpendLocked {
		t.Fatalf("read while locked: %v", err)
	}
	if err := svc.UnlockSpending("ann", "wrong horse battery"); err == nil {
		t.Fatal("a wrong passphrase opened it")
	}
	if err := svc.UnlockSpending("ann", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	_, txns, err := svc.SpendData("ann")
	if err != nil || len(txns) != 1 || txns[0].Desc != "SAFEWAY #12 SAN JOSE" {
		t.Fatalf("%+v %v", txns, err)
	}
	// It locks itself when left alone.
	st := svc.sp()
	st.mu.Lock()
	st.sessions["ann"].until = time.Now().Add(-time.Second)
	st.mu.Unlock()
	svc.SweepSpendSessions()
	if svc.GetSpendStatus("ann").Unlocked {
		t.Fatal("still open")
	}
	// A new passphrase; the old one stops working; the data stays.
	if err := svc.ChangeSpendPassphrase(ctx, "ann", "correct horse battery", "staple mountain river"); err != nil {
		t.Fatal(err)
	}
	if err := svc.UnlockSpending("ann", "correct horse battery"); err == nil {
		t.Fatal("the old passphrase still works")
	}
	if err := svc.UnlockSpending("ann", "staple mountain river"); err != nil {
		t.Fatal(err)
	}
	if _, txns, _ := svc.SpendData("ann"); len(txns) != 1 {
		t.Fatal("data lost with the new passphrase")
	}
	// bo has none of it.
	if _, _, err := svc.SpendData("bo"); err == nil {
		t.Fatal("bo read spending")
	}
	if err := svc.DeleteSpending(ctx, "ann"); err != nil || svc.GetSpendStatus("ann").SetUp || len(svc.recEntries(recSpend, "ann/")) != 0 {
		t.Fatal("not deleted")
	}
}

func TestSpendingImports(t *testing.T) {
	model := &scripted{reply: func(req llm.ChatRequest, n int) llm.ChatResponse {
		sys := req.Messages[0].Content
		user := req.Messages[len(req.Messages)-1].Content
		if strings.Contains(sys, "sort bank transactions") {
			out := map[string]any{}
			for _, m := range strings.Split(user[strings.Index(user, "Merchants to sort:")+len("Merchants to sort:\n"):], "\n") {
				switch {
				case strings.Contains(m, "netflix"):
					out[m] = map[string]any{"category": "Subscriptions", "sure": true}
				case m != "":
					out[m] = map[string]any{"category": "Other", "sure": false}
				}
			}
			b, _ := json.Marshal(out)
			return llm.ChatResponse{Content: string(b)}
		}
		return llm.ChatResponse{Content: "?"}
	}}
	svc, _ := filesService(t, model)
	ctx := t.Context()
	ann := User{ID: "ann"}
	if _, err := svc.SaveBot(ctx, Bot{Name: "ledger", Backend: "fake", Owner: "ann"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	if _, err := svc.ReadSpendFile(ctx, ann, "a.csv", []byte("x"), SpendImportOptions{}); err != ErrSpendLocked {
		t.Fatalf("read before set-up: %v", err)
	}
	if err := svc.SetUpSpending(ctx, "ann", "correct horse battery"); err != nil {
		t.Fatalf("svc.SetUpSpending: %v", err)
	}
	csv := "Date,Description,Amount\n03/01/2026,SAFEWAY #1,-50.00\n03/02/2026,NETFLIX.COM,-15.49\n03/03/2026,CORNER CAFE,-4.50\n03/28/2026,PAYROLL,2000.00\n"
	p, err := svc.ReadSpendFile(ctx, ann, "bank.csv", []byte(csv), SpendImportOptions{Account: "Checking"})
	if err != nil || p.Kind != "table" || p.Total != 4 || p.Txns[0].Account != "Checking" {
		t.Fatalf("%+v %v", p, err)
	}
	// Settings: a rule and a budget; a cloud bot is refused.
	if _, err := svc.SaveProvider(ctx, Provider{Name: "cloudy", Kind: llm.KindOpenAI, BaseURL: "http://127.0.0.1:1", APIKey: "k", DefaultModel: "m", Cloud: true}); err != nil {
		t.Fatalf("svc.SaveProvider: %v", err)
	}
	if _, err := svc.SaveBot(ctx, Bot{Name: "sky", Backend: "cloudy"}); err != nil {
		t.Fatalf("svc.SaveBot: %v", err)
	}
	set, _, _ := svc.SpendData("ann")
	set.Rules = []spend.Rule{{Match: "safeway", Category: "Groceries"}, {Match: "payroll", Category: "Income", Sign: "in"}}
	set.Budgets = map[string]int64{"Groceries": 40000}
	set.Bot = "sky"
	if _, err := svc.SaveSpendSettings(ctx, User{ID: "ann", IsAdmin: true}, set); err == nil || !strings.Contains(err.Error(), "cloud") {
		t.Fatalf("a cloud bot: %v", err)
	}
	set.Bot = "ledger"
	if _, err := svc.SaveSpendSettings(ctx, ann, set); err != nil {
		t.Fatal(err)
	}
	n, err := svc.AddSpendFile(ctx, ann, p.ID)
	if err != nil || n != 4 {
		t.Fatalf("%d %v", n, err)
	}
	// The same file again: all duplicates.
	p2, _ := svc.ReadSpendFile(ctx, ann, "bank.csv", []byte(csv), SpendImportOptions{Account: "Checking"})
	if p2.Duplicates != 4 {
		t.Fatalf("%+v", p2)
	}
	if n, _ := svc.AddSpendFile(ctx, ann, p2.ID); n != 0 {
		t.Fatal("duplicates added")
	}
	// The model sorts the rest in the background: sure ones, and ones for you.
	deadline := time.Now().Add(5 * time.Second)
	time.Sleep(50 * time.Millisecond)
	for svc.GetSpendStatus("ann").Busy != "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	_, txns, _ := svc.SpendData("ann")
	by := map[string]spend.Txn{}
	for _, t := range txns {
		by[spend.Merchant(t.Desc)] = t
	}
	if by["safeway"].How != "rule" || by["netflix com"].Category != "Subscriptions" || by["netflix com"].Unsure || !by["corner cafe"].Unsure || by["payroll"].Category != "Income" {
		t.Fatalf("%+v", txns)
	}
	// Sorting by hand, remembered as a rule.
	if err := svc.SetSpendCategory(ctx, "ann", []string{by["corner cafe"].ID}, "Dining", true); err != nil {
		t.Fatal(err)
	}
	set, txns, _ = svc.SpendData("ann")
	if set.Rules[0].Match != "corner cafe" || set.Rules[0].Category != "Dining" {
		t.Fatalf("%+v", set.Rules)
	}
	// A receipt (a text file read as one) and a budget sheet.
	if _, err := svc.ReadSpendFile(ctx, ann, "r.pdf", []byte("not a pdf"), SpendImportOptions{Kind: "receipt"}); err == nil {
		t.Fatal("junk read as a receipt")
	}
	b, err := svc.ReadSpendFile(ctx, ann, "budget.csv", []byte("Category,Monthly\nDining,150\nGroceries,$450.00\nNonsense,3\n"), SpendImportOptions{Kind: "budget"})
	if err != nil || len(b.Budgets) != 2 || b.Budgets["Groceries"] != 45000 {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := svc.AddSpendFile(ctx, ann, b.ID); err != nil {
		t.Fatalf("svc.AddSpendFile: %v", err)
	}
	rep, err := svc.GetSpendReport("ann", time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC))
	if err != nil || len(rep.Months) != 1 || rep.Months[0].ByCategory["Groceries"] != 5000 || rep.Months[0].Income != 200000 || rep.Budgets["Dining"] != 15000 || len(rep.Forecast) != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	// Undo an import.
	set, _, _ = svc.SpendData("ann")
	if n, err := svc.DeleteSpendTxns(ctx, "ann", nil, set.Imports[0].ID); err != nil || n != 4 {
		t.Fatalf("%d %v", n, err)
	}
	// Locking drops files waiting to be added.
	p3, _ := svc.ReadSpendFile(ctx, ann, "bank.csv", []byte(csv), SpendImportOptions{})
	svc.LockSpending("ann")
	if err := svc.UnlockSpending("ann", "correct horse battery"); err != nil {
		t.Fatalf("svc.UnlockSpending: %v", err)
	}
	if _, err := svc.AddSpendFile(ctx, ann, p3.ID); err == nil {
		t.Fatal("a waiting file outlived the lock")
	}
}
