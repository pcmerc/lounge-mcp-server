package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The page's script and stylesheet are linked as /static/app.js?v=<hash of
// all static files>. A new build changes the hash, so browsers fetch the new
// files on the next page load instead of reusing a stale copy (which showed
// up as features "missing" after an upgrade). Versioned files are cached for
// good; anything else is revalidated with an ETag. The script is split into
// ES modules that import each other as "./name.js"; those imports get the
// same ?v=, so every module is cached the same way and each is loaded once.

type assets struct {
	static  fs.FS
	files   http.Handler
	version string
	index   []byte
	scripts map[string][]byte // modules with their imports versioned
}

var moduleImport = regexp.MustCompile(`((?:from|import)\s*\(?\s*")\./([a-z0-9-]+\.js)"`)

func newAssets() (*assets, error) {
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	var names []string
	if err := fs.WalkDir(static, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, path)
		}
		return err
	}); err != nil {
		return nil, err
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, err := fs.ReadFile(static, n)
		if err != nil {
			return nil, err
		}
		h.Write([]byte(n))
		h.Write(b)
	}
	version := hex.EncodeToString(h.Sum(nil))[:12]
	index, err := fs.ReadFile(static, "index.html")
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"/static/app.js", "/static/style.css", "/static/theme.js"} {
		index = bytes.ReplaceAll(index, []byte(`"`+f+`"`), []byte(`"`+f+"?v="+version+`"`))
	}
	scripts := map[string][]byte{}
	for _, n := range names {
		if !strings.HasSuffix(n, ".js") {
			continue
		}
		b, _ := fs.ReadFile(static, n)
		if moduleImport.Match(b) {
			scripts[n] = moduleImport.ReplaceAll(b, []byte(`${1}./${2}?v=`+version+`"`))
		}
	}
	return &assets{static: static, files: http.FileServerFS(static), version: version, index: index, scripts: scripts}, nil
}

func (a *assets) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"index-`+a.version+`"`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(a.index))
}

func (a *assets) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("v") == a.version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", `"`+a.version+`"`)
	if b, ok := a.scripts[r.URL.Path]; ok {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		http.ServeContent(w, r, r.URL.Path, time.Time{}, bytes.NewReader(b))
		return
	}
	a.files.ServeHTTP(w, r)
}
