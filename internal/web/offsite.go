package web

// Off-site backups (chat/offsite.go keeps the settings): after each backup
// is made, a copy is encrypted with the backup passphrase and sent to an
// S3-compatible bucket; the oldest copies there beyond the number to keep
// are deleted (or kept, if the bucket's Object Lock or rules say so). An
// admin can also send a backup now, and bring a copy back to this server
// (decrypted into the backup folder, ready for -restore).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/backup"
	"mcpserver/internal/backup/enc"
	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
	"mcpserver/internal/s3"
)

func init() {
	methods["adminOffsite"] = adminMethod((*Gateway).adminOffsite)
	methods["adminSaveOffsite"] = adminMethod((*Gateway).adminSaveOffsite)
	methods["adminTestOffsite"] = adminMethod((*Gateway).adminTestOffsite)
	methods["adminOffsiteSend"] = adminMethod((*Gateway).adminOffsiteSend)
	methods["adminOffsiteFetch"] = adminMethod((*Gateway).adminOffsiteFetch)
	sensitiveMethods["adminSaveOffsite"] = true  // where every account and chat is copied to
	sensitiveMethods["adminOffsiteFetch"] = true // brings a whole backup onto this server
	setLimit("adminTestOffsite", 60, time.Hour)
	setLimit("adminOffsiteFetch", 30, time.Hour)
}

// offsiteState: what the copier is doing and did last.
type offsiteState struct {
	mu      sync.Mutex
	busy    string // what's being done ("" when nothing)
	lastAt  time.Time
	lastOK  string // the last copy sent
	lastErr string
}

var copyNameRe = regexp.MustCompile(`^lounge-\d{8}-\d{6}\.tar\.gz\.enc$`)

func (g *Gateway) offsiteStart(what string) bool {
	g.offsiteSt.mu.Lock()
	defer g.offsiteSt.mu.Unlock()
	if g.offsiteSt.busy != "" {
		return false
	}
	g.offsiteSt.busy = what
	return true
}

func (g *Gateway) offsiteDone(sent string, err error) {
	g.offsiteSt.mu.Lock()
	defer g.offsiteSt.mu.Unlock()
	g.offsiteSt.busy = ""
	g.offsiteSt.lastAt = time.Now().UTC()
	g.offsiteSt.lastErr = ""
	if err != nil {
		g.offsiteSt.lastErr = err.Error()
	} else if sent != "" {
		g.offsiteSt.lastOK = sent
	}
}

// offsiteAfter runs after each backup (backup.Manager.SetAfter).
func (g *Gateway) offsiteAfter(path string, info backup.Info) {
	if !g.chat.OffsiteFull().On {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	if err := g.offsiteSend(ctx, path, info.Name); err != nil {
		g.log.Printf("backup: off-site copy of %s failed: %v", info.Name, err)
	}
}

// offsiteSend encrypts a backup on the way to the bucket, then prunes.
func (g *Gateway) offsiteSend(ctx context.Context, path, name string) (err error) {
	if !g.offsiteStart("sending " + name) {
		return errors.New("an off-site copy is being sent or fetched already")
	}
	defer func() { g.offsiteDone(name+enc.EncSuffix, err) }()
	o := g.chat.OffsiteFull()
	c, o, err := g.chat.OffsiteClient(o)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(enc.Encrypt(pw, f, o.Passphrase)) }()
	start := time.Now()
	key := o.Prefix + name + enc.EncSuffix
	if err := c.Upload(ctx, key, pr, enc.EncryptedSize(st.Size())); err != nil {
		pr.CloseWithError(err)
		return fmt.Errorf("sending it: %w", err)
	}
	g.log.Printf("backup: off-site copy %s sent to %s (%s) in %s", key, o.Bucket, humanSize(enc.EncryptedSize(st.Size())), time.Since(start).Round(time.Second))
	g.note(nil, "system", "backup.offsite", key, true, "")
	if o.Keep > 0 {
		g.offsitePrune(ctx, c, o)
	}
	return nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}

// offsiteCopies lists the copies in the bucket, newest first.
func offsiteCopies(ctx context.Context, c *s3.Client, prefix string) ([]s3.Object, error) {
	objs, _, err := c.List(ctx, prefix, "/", 5000)
	if err != nil {
		return nil, err
	}
	var out []s3.Object
	for _, ob := range objs {
		if copyNameRe.MatchString(strings.TrimPrefix(ob.Key, prefix)) {
			out = append(out, ob)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key > out[j].Key })
	return out, nil
}

// offsitePrune deletes the oldest copies beyond o.Keep. A copy the bucket
// won't delete (Object Lock) stays, and is tried again next time.
func (g *Gateway) offsitePrune(ctx context.Context, c *s3.Client, o chat.Offsite) {
	list, err := offsiteCopies(ctx, c, o.Prefix)
	if err != nil {
		g.log.Printf("backup: listing off-site copies: %v", err)
		return
	}
	for _, ob := range list[min(len(list), o.Keep):] {
		if err := c.Delete(ctx, ob.Key); err != nil {
			g.log.Printf("backup: off-site copy %s stays (%v)", ob.Key, err)
			continue
		}
		g.log.Printf("backup: removed old off-site copy %s", ob.Key)
	}
}

// ---------------------------------------------------------------- methods

func (g *Gateway) adminOffsite(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	o := g.chat.OffsiteSettings()
	g.offsiteSt.mu.Lock()
	st := map[string]any{"busy": g.offsiteSt.busy, "last_at": g.offsiteSt.lastAt, "last_sent": g.offsiteSt.lastOK, "last_error": g.offsiteSt.lastErr}
	g.offsiteSt.mu.Unlock()
	out := map[string]any{"settings": o, "status": st, "copies": []any{}}
	if o.Endpoint != "" && o.HasSecret {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		full := g.chat.OffsiteFull()
		if c, full, err := g.chat.OffsiteClient(full); err == nil {
			list, err := offsiteCopies(ctx, c, full.Prefix)
			if err != nil {
				out["list_error"] = err.Error()
			}
			copies := []map[string]any{}
			for _, ob := range list {
				copies = append(copies, map[string]any{"name": strings.TrimPrefix(ob.Key, full.Prefix), "size": ob.Size, "made": ob.Modified})
			}
			out["copies"] = copies
		}
	}
	return out, nil
}

func (g *Gateway) adminSaveOffsite(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Offsite
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveOffsite(ctx, p); err != nil {
		return nil, inputOrInternal(err)
	}
	o := g.chat.OffsiteSettings()
	g.log.Printf("web: %s saved off-site backups: on=%v %s bucket %s keep %d", me.ID, o.On, o.Endpoint, o.Bucket, o.Keep)
	g.note(nil, me.ID, "backup.offsite.settings", o.Bucket, true, "")
	return map[string]any{"settings": o}, nil
}

// adminTestOffsite: lists the folder, writes a small object and deletes it.
func (g *Gateway) adminTestOffsite(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.Offsite
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	c, o, err := g.chat.OffsiteClient(p)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := offsiteCopies(ctx, c, o.Prefix)
	if err != nil {
		return map[string]any{"ok": false, "error": "listing the bucket: " + err.Error()}, nil
	}
	key := o.Prefix + ".lounge-write-test"
	if err := c.Put(ctx, key, []byte("The Lounge checks it can write here; this can be deleted."), "text/plain"); err != nil {
		return map[string]any{"ok": false, "error": "writing: " + err.Error()}, nil
	}
	note := ""
	if err := c.Delete(ctx, key); err != nil {
		note = " It couldn't delete its test file (" + err.Error() + "): with Object Lock that's expected; then set Keep to 0 and let the bucket's rules remove old copies."
	}
	return map[string]any{"ok": true, "message": fmt.Sprintf("Connected; it can write there. %d copies there now.%s", len(list), note)}, nil
}

// adminOffsiteSend sends one of this server's backups now (in the background).
func (g *Gateway) adminOffsiteSend(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	var p struct {
		Name string `json:"name"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	path, err := g.backups.Path(p.Name)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That backup isn't there.")
	}
	if !g.chat.OffsiteSettings().HasPassphrase {
		return nil, badParams("Save the off-site settings first.")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		if err := g.offsiteSend(ctx, path, p.Name); err != nil {
			g.log.Printf("backup: off-site copy of %s failed: %v", p.Name, err)
		}
	}()
	g.log.Printf("web: %s is sending backup %s off-site", me.ID, p.Name)
	return map[string]any{"started": true}, nil
}

// adminOffsiteFetch brings a copy back: decrypted into the backup folder.
func (g *Gateway) adminOffsiteFetch(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	if e := g.backupsOff(); e != nil {
		return nil, e
	}
	var p struct {
		Name       string `json:"name"`
		Passphrase string `json:"passphrase"` // blank: the saved one
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if !copyNameRe.MatchString(p.Name) {
		return nil, badParams("That isn't an off-site copy's name.")
	}
	dst := filepath.Join(g.backups.Dir, strings.TrimSuffix(p.Name, enc.EncSuffix))
	if _, err := os.Stat(dst); err == nil {
		return nil, badParams("That backup is on this server already.")
	}
	o := g.chat.OffsiteFull()
	c, o, err := g.chat.OffsiteClient(o)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	pass := p.Passphrase
	if pass == "" {
		pass = o.Passphrase
	}
	if !g.offsiteStart("fetching " + p.Name) {
		return nil, badParams("An off-site copy is being sent or fetched already; wait for it to finish.")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		pr, pw := io.Pipe()
		go func() {
			_, err := c.GetTo(ctx, o.Prefix+p.Name, pw)
			pw.CloseWithError(err)
		}()
		err := enc.DecryptTo(dst, pr, pass)
		pr.CloseWithError(errors.New("stopped"))
		if errors.Is(err, enc.ErrPassphrase) {
			err = errors.New("the passphrase doesn't open this copy (or it was changed)")
		}
		if err != nil {
			g.log.Printf("backup: fetching off-site copy %s failed: %v", p.Name, err)
		} else {
			g.log.Printf("backup: %s fetched off-site copy %s into %s", me.ID, p.Name, dst)
		}
		g.offsiteDone("", err)
	}()
	return map[string]any{"started": true}, nil
}
