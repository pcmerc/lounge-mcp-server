package web

// Spending (chat/spending.go): someone's own transactions, locked with their
// passphrase. Every method acts on the signed-in person's own record only.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/media"
	"mcpserver/internal/spend"
)

func init() {
	for name, fn := range map[string]method{
		"spendStatus":           (*Gateway).spendStatus,
		"spendSetUp":            (*Gateway).spendSetUp,
		"spendUnlock":           (*Gateway).spendUnlock,
		"spendLock":             (*Gateway).spendLock,
		"spendChangePassphrase": (*Gateway).spendChangePassphrase,
		"spendDelete":           (*Gateway).spendDelete,
		"spendData":             (*Gateway).spendData,
		"spendReport":           (*Gateway).spendReport,
		"spendSaveSettings":     (*Gateway).spendSaveSettings,
		"spendSetCategory":      (*Gateway).spendSetCategory,
		"spendAddTxn":           (*Gateway).spendAddTxn,
		"spendDeleteTxns":       (*Gateway).spendDeleteTxns,
		"spendRemap":            (*Gateway).spendRemap,
		"spendAddFile":          (*Gateway).spendAddFile,
		"spendSort":             (*Gateway).spendSort,
	} {
		methods[name] = fn
	}
	// Guessing passphrases: a handful of tries an hour.
	setLimit("spendUnlock", 20, time.Hour)
	setLimit("spendChangePassphrase", 10, time.Hour)
	setLimit("spendSetUp", 10, time.Hour)
	setLimit("spendSort", 30, time.Hour)
	sensitiveMethods["spendDelete"] = true // it can't be undone
}

// spendErr: a locked record says so plainly, so the page can ask for the
// passphrase.
func spendErr(err error) *mcp.Error {
	if errors.Is(err, chat.ErrSpendLocked) {
		return mcp.NewError(mcp.CodeInvalidParams, "Your spending is locked.")
	}
	return inputOrInternal(err)
}

func (g *Gateway) spendOn() *mcp.Error {
	if !g.chat.FeatureOn(chat.FeatureSpending) {
		return mcp.NewError(mcp.CodeNotFound, "Spending is off on this server.")
	}
	return nil
}

func (g *Gateway) spendStatus(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if e := g.spendOn(); e != nil {
		return nil, e
	}
	return g.chat.GetSpendStatus(me.ID), nil
}

type passphrase struct {
	Passphrase string `json:"passphrase"`
	New        string `json:"new"`
}

func (g *Gateway) spendSetUp(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p passphrase
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.spendOn(); e != nil {
		return nil, e
	}
	if err := g.chat.SetUpSpending(ctx, me.ID, p.Passphrase); err != nil {
		return nil, spendErr(err)
	}
	return g.chat.GetSpendStatus(me.ID), nil
}

func (g *Gateway) spendUnlock(_ context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p passphrase
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if e := g.spendOn(); e != nil {
		return nil, e
	}
	if err := g.chat.UnlockSpending(me.ID, p.Passphrase); err != nil {
		return nil, spendErr(err)
	}
	return g.chat.GetSpendStatus(me.ID), nil
}

func (g *Gateway) spendLock(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	g.chat.LockSpending(me.ID)
	return g.chat.GetSpendStatus(me.ID), nil
}

func (g *Gateway) spendChangePassphrase(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p passphrase
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.ChangeSpendPassphrase(ctx, me.ID, p.Passphrase, p.New); err != nil {
		return nil, spendErr(err)
	}
	return map[string]bool{"ok": true}, nil
}

func (g *Gateway) spendDelete(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Confirm string `json:"confirm"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if p.Confirm != "DELETE" {
		return nil, badParams("Type DELETE to delete all your spending.")
	}
	if err := g.chat.DeleteSpending(ctx, me.ID); err != nil {
		return nil, spendErr(err)
	}
	return g.chat.GetSpendStatus(me.ID), nil
}

func (g *Gateway) spendData(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	set, txns, err := g.chat.SpendData(me.ID)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]any{"settings": set, "txns": txns, "status": g.chat.GetSpendStatus(me.ID)}, nil
}

func (g *Gateway) spendReport(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	r, err := g.chat.GetSpendReport(me.ID, time.Now())
	if err != nil {
		return nil, spendErr(err)
	}
	return r, nil
}

func (g *Gateway) spendSaveSettings(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.SpendSettings
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	set, err := g.chat.SaveSpendSettings(ctx, *me, p)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]any{"settings": set}, nil
}

func (g *Gateway) spendSetCategory(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		IDs      []string `json:"ids"`
		Category string   `json:"category"`
		Remember bool     `json:"remember"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if len(p.IDs) == 0 || len(p.IDs) > 5000 {
		return nil, badParams("Choose 1 to 5000 transactions.")
	}
	if err := g.chat.SetSpendCategory(ctx, me.ID, p.IDs, p.Category, p.Remember); err != nil {
		return nil, spendErr(err)
	}
	return map[string]bool{"ok": true}, nil
}

func (g *Gateway) spendAddTxn(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p spend.Txn
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	t, err := g.chat.AddSpendTxn(ctx, me.ID, p)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]any{"txn": t}, nil
}

func (g *Gateway) spendDeleteTxns(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		IDs    []string `json:"ids"`
		Import string   `json:"import"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	n, err := g.chat.DeleteSpendTxns(ctx, me.ID, p.IDs, p.Import)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]int{"deleted": n}, nil
}

func (g *Gateway) spendRemap(_ context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID      string        `json:"id"`
		Mapping spend.Mapping `json:"mapping"`
		Flip    bool          `json:"flip"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	pv, err := g.chat.RemapSpendFile(me.ID, p.ID, p.Mapping, p.Flip)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]any{"preview": pv}, nil
}

func (g *Gateway) spendAddFile(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		ID string `json:"id"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	n, err := g.chat.AddSpendFile(ctx, *me, p.ID)
	if err != nil {
		return nil, spendErr(err)
	}
	return map[string]any{"added": n, "status": g.chat.GetSpendStatus(me.ID)}, nil
}

func (g *Gateway) spendSort(ctx context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	if err := g.chat.SortSpending(ctx, *me); err != nil {
		return nil, spendErr(err)
	}
	return g.chat.GetSpendStatus(me.ID), nil
}

// POST /ui/spend/read: file, kind, account, flip. Reads one file for the
// person to check; the file itself isn't kept.
func (g *Gateway) handleSpendRead(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if e := g.spendOn(); e != nil {
		fail(http.StatusNotFound, e.Message)
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of files for one hour. Try again a bit later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, media.MaxUpload+1<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		fail(http.StatusBadRequest, "The upload didn't arrive in one piece (files can be up to 20 MB).")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	files := r.MultipartForm.File["file"]
	if len(files) != 1 {
		fail(http.StatusBadRequest, "Choose one file.")
		return
	}
	f, err := files[0].Open()
	if err != nil {
		fail(http.StatusBadRequest, "Couldn't read the file.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, media.MaxUpload+1))
	f.Close()
	if err != nil || len(data) > media.MaxUpload {
		fail(http.StatusRequestEntityTooLarge, "Files can be up to 20 MB.")
		return
	}
	g.chatUploads.fail(me.ID) // counts files
	opt := chat.SpendImportOptions{Kind: r.FormValue("kind"), Account: r.FormValue("account"), Flip: r.FormValue("flip") == "1"}
	if opt.Kind != "" && opt.Kind != "auto" && opt.Kind != "receipt" && opt.Kind != "budget" {
		fail(http.StatusBadRequest, "Unknown kind of file.")
		return
	}
	pv, err := g.chat.ReadSpendFile(r.Context(), *me, cleanFileName(files[0].Filename), data, opt)
	if err != nil {
		if e := spendErr(err); e != nil {
			status := http.StatusBadRequest
			if e.Code == mcp.CodeInternal {
				status = http.StatusInternalServerError
				g.log.Printf("web: reading a spending file: %v", err)
				e.Message = "Couldn't read that file."
			}
			fail(status, e.Message)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": pv})
}
