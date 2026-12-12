package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/mcp"
)

// Projects in the browser: reading files, downloading one file or a .zip,
// adding files (or a .zip), and previewing websites.
//
// Previews run code a model wrote, so they never run as the Lounge:
//
//   - They're served from a separate address when one is set up
//     (-preview-addr, or -preview-url for a subdomain), so the page has a
//     different origin from the Lounge.
//   - Every preview response carries "Content-Security-Policy: sandbox", so
//     even opened directly in a tab the page gets an opaque origin: no
//     cookies, no storage, no same-origin requests to the Lounge.
//   - The preview address uses no session: a signed link names the version
//     and the person, expires after a few hours, and is checked against what
//     that person can still read on every request.

const (
	previewLifetime  = 30 * time.Minute // short: the link is the permission (audit L8)
	maxProjectUpload = 30 << 20
	maxZipEntries    = 2000
)

func init() {
	methods["project"] = (*Gateway).project
	methods["projectFile"] = (*Gateway).projectFile
}

// PreviewConfig says where previews are served.
type PreviewConfig struct {
	// URL is the preview address's base, e.g. https://preview.lounge.lan
	// (a subdomain pointing at this server, or a proxy).
	URL string
	// Port is used when URL is empty: previews are on the same host name as
	// the Lounge, on this port (-preview-addr :8444).
	Port int
}

func (g *Gateway) previewsSeparate() bool { return g.preview.URL != "" || g.preview.Port != 0 }

// previewOrigin is the preview address as seen from a request to the Lounge
// (for the frame-src the Lounge page allows). "" without a separate address.
func (g *Gateway) previewOrigin(r *http.Request) string {
	if g.preview.URL != "" {
		u, err := url.Parse(g.preview.URL)
		if err != nil {
			return ""
		}
		return u.Scheme + "://" + u.Host
	}
	if g.preview.Port != 0 {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if strings.Contains(host, ":") { // IPv6
			host = "[" + host + "]"
		}
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		return fmt.Sprintf("%s://%s:%d", scheme, host, g.preview.Port)
	}
	return ""
}

// ---------------------------------------------------------------- reading

type projectParams struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	Path           string `json:"path"`
}

// projectAt loads a version for someone who can read its conversation.
func (g *Gateway) projectAt(ctx context.Context, me *chat.User, convID, msgID string) (*chat.Project, []chat.ProjectVersion, *mcp.Error) {
	if !g.chat.FilesOn() {
		return nil, nil, mcp.NewError(mcp.CodeNotFound, "Files are turned off on this server.")
	}
	if _, e := g.readable(ctx, me, convID); e != nil {
		return nil, nil, e
	}
	p, hist, err := g.chat.ProjectAt(ctx, convID, msgID)
	if err != nil {
		return nil, nil, mcp.NewError(mcp.CodeNotFound, "Those files aren't there any more.")
	}
	return p, hist, nil
}

// project returns a version's file list, the project's history, and a
// preview link when it has web pages.
func (g *Gateway) project(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p projectParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	proj, hist, e := g.projectAt(ctx, me, p.ConversationID, p.MessageID)
	if e != nil {
		return nil, e
	}
	out := map[string]any{"project": proj, "history": hist}
	views := artifactViews(proj)
	if len(views) > 0 {
		out["artifacts"] = views
	}
	if len(views) > 0 {
		tok := g.previewToken(p.ConversationID, p.MessageID, me.ID, time.Now().Add(previewLifetime))
		pv := map[string]any{"path": "/ui/preview/" + tok + "/", "separate": g.previewsSeparate()}
		switch {
		case g.preview.URL != "":
			pv["url"] = strings.TrimRight(g.preview.URL, "/") + "/p/" + tok + "/"
		case g.preview.Port != 0:
			pv["port"] = g.preview.Port
			pv["path"] = "/p/" + tok + "/"
		}
		out["preview"] = pv
	}
	return out, nil
}

// projectFile returns one file's text (binary files: just the facts).
func (g *Gateway) projectFile(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p projectParams
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	proj, _, e := g.projectAt(ctx, me, p.ConversationID, p.MessageID)
	if e != nil {
		return nil, e
	}
	data, f, err := g.chat.ProjectFileData(proj, p.ConversationID, p.Path)
	if err != nil {
		return nil, mcp.NewError(mcp.CodeNotFound, "That file isn't in this version.")
	}
	out := map[string]any{"path": f.Path, "size": f.Size, "binary": f.Binary}
	if !f.Binary {
		out["text"] = string(data)
	}
	return out, nil
}

// ---------------------------------------------------------------- downloads

// handleProjectDownload serves GET /ui/projects/{conv}/{msg}/zip and
// /ui/projects/{conv}/{msg}/file?path=..., always as downloads.
func (g *Gateway) handleProjectDownload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	convID, msgID, what := r.PathValue("conv"), r.PathValue("msg"), r.PathValue("what")
	proj, _, e := g.projectAt(r.Context(), me, convID, msgID)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	switch what {
	case "file":
		data, f, err := g.chat.ProjectFileData(proj, convID, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// Always a download, never shown in the Lounge's own origin.
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(f.Path)}))
		h.Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
	case "zip":
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		folder := fmt.Sprintf("%s-v%d", proj.Name, proj.Version)
		for _, f := range proj.Files {
			data, _, err := g.chat.ProjectFileData(proj, convID, f.Path)
			if err != nil {
				continue
			}
			fw, err := zw.CreateHeader(&zip.FileHeader{Name: folder + "/" + f.Path, Method: zip.Deflate, Modified: time.Now()})
			if err != nil {
				http.Error(w, "couldn't make the zip", http.StatusInternalServerError)
				return
			}
			if _, err := fw.Write(data); err != nil {
				http.Error(w, "couldn't make the zip", http.StatusInternalServerError)
				return
			}
		}
		if err := zw.Close(); err != nil {
			http.Error(w, "couldn't make the zip", http.StatusInternalServerError)
			return
		}
		h.Set("Content-Type", "application/zip")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": folder + ".zip"}))
		h.Set("Content-Length", strconv.Itoa(buf.Len()))
		_, _ = w.Write(buf.Bytes())
	default:
		http.NotFound(w, r)
	}
}

// ---------------------------------------------------------------- adding files

// handleProjectUpload takes POST /ui/projects/upload (multipart): a
// conversation_id, an optional project and content (a message, which asks
// bots to reply like any message), and "files" (with their relative paths
// in "paths", in the same order) or one .zip.
func (g *Gateway) handleProjectUpload(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if !g.chat.FilesOn() {
		fail(http.StatusNotFound, "Files are turned off on this server.")
		return
	}
	if g.chatUploads.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of uploads for one hour. Try again a bit later.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxProjectUpload)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("That's more than %d MB at once.", maxProjectUpload>>20))
			return
		}
		fail(http.StatusBadRequest, "The upload didn't arrive in one piece. Try again.")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	c, e := g.readable(r.Context(), me, r.FormValue("conversation_id"))
	if e != nil {
		fail(http.StatusNotFound, "That conversation doesn't exist.")
		return
	}
	if !c.IsMember(chat.KindUser, me.ID) && !isPublicRoom(&c) {
		fail(http.StatusForbidden, "Join this room first.")
		return
	}
	headers := r.MultipartForm.File["files"]
	if len(headers) == 0 {
		fail(http.StatusBadRequest, "Choose files or a .zip to add.")
		return
	}
	var paths []string
	_ = json.Unmarshal([]byte(r.FormValue("paths")), &paths)

	var files []chat.FileInput
	var skipped []string
	for i, fh := range headers {
		f, err := fh.Open()
		if err != nil {
			fail(http.StatusBadRequest, "Couldn't read "+cleanFileName(fh.Filename)+".")
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxProjectUpload+1))
		f.Close()
		if err != nil {
			fail(http.StatusBadRequest, "Couldn't read "+cleanFileName(fh.Filename)+".")
			return
		}
		name := fh.Filename
		if i < len(paths) && strings.TrimSpace(paths[i]) != "" {
			name = paths[i]
		}
		if len(headers) == 1 && strings.EqualFold(path.Ext(name), ".zip") {
			got, skip, err := unzipProject(data)
			if err != nil {
				fail(http.StatusBadRequest, capitalize(err.Error())+".")
				return
			}
			files, skipped = got, skip
			break
		}
		p, err := chat.CleanProjectPath(name)
		if err != nil {
			fail(http.StatusBadRequest, capitalize(err.Error())+".")
			return
		}
		files = append(files, chat.FileInput{Path: p, Data: data, Binary: true})
	}
	files, skipped = dropJunk(files, skipped)
	if len(files) == 0 {
		fail(http.StatusBadRequest, "There were no files to add.")
		return
	}
	if len(files) > chat.MaxProjectFiles {
		fail(http.StatusBadRequest, fmt.Sprintf("That's %d files; a project can have up to %d.", len(files), chat.MaxProjectFiles))
		return
	}
	var total int64
	for _, f := range files {
		total += int64(len(f.Data))
	}
	record, err := g.chargeUpload(r.Context(), me, total)
	if err != nil {
		fail(http.StatusTooManyRequests, capitalize(err.Error())+".")
		return
	}
	g.chatUploads.fail(me.ID)
	res, err := g.chat.Send(r.Context(), chat.SendParams{
		ConversationID: c.ID, User: chat.Participant{ID: me.ID, Name: me.Label()},
		Content: r.FormValue("content"), Async: true, Files: files, Project: r.FormValue("project"),
	})
	if err != nil && res.Message.ID == "" {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			return
		}
		g.log.Printf("web: adding files in %s: %v", c.ID, err)
		fail(http.StatusInternalServerError, "Couldn't add the files.")
		return
	}
	record()
	g.unarchiveForMe(r.Context(), me, c.ID)
	writeJSON(w, http.StatusOK, map[string]any{"message": res.Message, "note": res.Note, "skipped": skipped})
}

// unzipProject reads a .zip with limits (entries, sizes as actually read, not
// as the zip claims), dropping one folder that holds everything.
func unzipProject(data []byte) ([]chat.FileInput, []string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, errors.New("that .zip couldn't be opened")
	}
	if len(zr.File) > maxZipEntries {
		return nil, nil, fmt.Errorf("that .zip has %d entries; up to %d can be added", len(zr.File), maxZipEntries)
	}
	var files []chat.FileInput
	var skipped []string
	total := 0
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || zf.Mode()&0o170000 == 0o120000 { // folders and symlinks
			continue
		}
		name := strings.ReplaceAll(zf.Name, "\\", "/")
		p, err := chat.CleanProjectPath(name)
		if err != nil {
			skipped = append(skipped, name)
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, nil, fmt.Errorf("couldn't read %s from the .zip", p)
		}
		b, err := io.ReadAll(io.LimitReader(rc, chat.MaxProjectBinary+1))
		rc.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("couldn't read %s from the .zip", p)
		}
		if len(b) > chat.MaxProjectBinary {
			return nil, nil, fmt.Errorf("%s is too big", p)
		}
		total += len(b)
		if total > chat.MaxProjectBytes {
			return nil, nil, fmt.Errorf("the .zip unpacks to more than %d MB", chat.MaxProjectBytes>>20)
		}
		files = append(files, chat.FileInput{Path: p, Data: b, Binary: true})
	}
	// One folder around everything (mysite/index.html …): take it off.
	if len(files) > 0 {
		first := strings.SplitN(files[0].Path, "/", 2)
		if len(first) == 2 {
			prefix := first[0] + "/"
			all := true
			for _, f := range files {
				all = all && strings.HasPrefix(f.Path, prefix)
			}
			if all {
				for i := range files {
					files[i].Path = strings.TrimPrefix(files[i].Path, prefix)
				}
			}
		}
	}
	return files, skipped, nil
}

// dropJunk leaves out what nobody wants in a project: version control,
// dependencies, editor and OS clutter.
func dropJunk(files []chat.FileInput, skipped []string) ([]chat.FileInput, []string) {
	junkDirs := map[string]bool{".git": true, "node_modules": true, "__MACOSX": true, "__pycache__": true, ".venv": true, "venv": true, ".idea": true, ".vscode": true}
	var keep []chat.FileInput
	dropped := map[string]bool{}
	for _, f := range files {
		parts := strings.Split(f.Path, "/")
		junk := false
		for _, seg := range parts[:len(parts)-1] {
			if junkDirs[seg] {
				junk = true
				if !dropped[seg] {
					dropped[seg] = true
					skipped = append(skipped, seg+"/")
				}
			}
		}
		base := parts[len(parts)-1]
		if base == ".DS_Store" || base == "Thumbs.db" || strings.HasPrefix(base, "._") {
			junk = true
		}
		if !junk {
			keep = append(keep, f)
		}
	}
	return keep, skipped
}

// ---------------------------------------------------------------- previews

// previewToken signs conversation|message|user|expiry. The key is the
// session secret with its own label, so a preview link can't be used as a
// session and the other way round.
func (g *Gateway) previewToken(convID, msgID, userID string, exp time.Time) string {
	payload := convID + "|" + msgID + "|" + userID + "|" + strconv.FormatInt(exp.Unix(), 36)
	sig := g.sess.sign([]byte("lounge-preview:" + payload))[:18]
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (g *Gateway) readPreviewToken(tok string) (convID, msgID, userID string, ok bool) {
	payloadB64, sigB64, found := strings.Cut(tok, ".")
	if !found {
		return
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(payloadB64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigB64)
	if err1 != nil || err2 != nil {
		return
	}
	if !hmac.Equal(sig, g.sess.sign([]byte("lounge-preview:" + string(payload)))[:18]) {
		return
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 4 {
		return
	}
	exp, err := strconv.ParseInt(parts[3], 36, 64)
	if err != nil || time.Now().Unix() > exp {
		return
	}
	return parts[0], parts[1], parts[2], true
}

// PreviewHandler serves previews on their own address: /p/<token>/<path>.
// Nothing else is served there.
func (g *Gateway) PreviewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{token}/{file...}", g.servePreview)
	mux.HandleFunc("GET /_lounge/lib/{version}/{name}", func(w http.ResponseWriter, r *http.Request) {
		serveArtifactLib(w, r, r.PathValue("version"), r.PathValue("name"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		previewHeaders(w)
		http.Error(w, "This address only shows previews of Lounge projects.", http.StatusNotFound)
	})
	return mux
}

// previewHeaders: a sandbox (opaque origin) whatever opens the page, no
// referrer (the link is in the URL), no devices, no caching.
func previewHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Del("Set-Cookie")
	h.Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), bluetooth=(), publickey-credentials-get=(), publickey-credentials-create=()")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	// The sandbox gives pages the origin "null"; module scripts and fetch()
	// of the project's own files need this. No credentials are involved.
	h.Set("Access-Control-Allow-Origin", "*")
}

// handleSamePreview serves previews from the Lounge's own address, only when
// no separate preview address is set up (still sandboxed).
func (g *Gateway) handleSamePreview(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("token") == "_lounge" && !g.previewsSeparate() { // /ui/preview/_lounge/lib/<version>/<name>
		if rest, ok := strings.CutPrefix(r.PathValue("file"), "lib/"); ok {
			version, name, _ := strings.Cut(rest, "/")
			serveArtifactLib(w, r, version, name)
			return
		}
	}
	if g.previewsSeparate() {
		previewHeaders(w)
		http.Error(w, "Previews are served from their own address on this server.", http.StatusNotFound)
		return
	}
	g.servePreview(w, r)
}

func (g *Gateway) servePreview(w http.ResponseWriter, r *http.Request) {
	previewHeaders(w)

	notFound := func(msg string) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, msg)
	}
	convID, msgID, userID, ok := g.readPreviewToken(r.PathValue("token"))
	if !ok {
		notFound("This preview link has expired. Open the preview again from the conversation.")
		return
	}
	ctx := r.Context()
	if _, ok := codeMark(msgID); ok { // a live code session page (code.go)
		tok := r.PathValue("token")
		prefix := r.URL.EscapedPath()
		if i := strings.Index(prefix, tok); i >= 0 {
			prefix = prefix[:i+len(tok)] + "/"
		}
		g.serveCodePage(w, r, convID, msgID, userID, r.PathValue("file"), prefix)
		return
	}
	u, err := g.chat.Store().GetUser(ctx, userID)
	if err != nil {
		notFound("This preview isn't available.")
		return
	}
	proj, _, e := g.projectAt(ctx, g.decorate(&u), convID, msgID)
	if e != nil {
		notFound("This preview isn't available.")
		return
	}
	file := r.PathValue("file")
	// Where this link's files start (…/p/<token>/ or /ui/preview/<token>/).
	tok := r.PathValue("token")
	prefix := r.URL.EscapedPath()
	if i := strings.Index(prefix, tok); i >= 0 {
		prefix = prefix[:i+len(tok)] + "/"
	}
	if view, ok := strings.CutPrefix(file, "_lounge/view/"); ok {
		if !g.renderArtifact(w, proj, convID, view, prefix) {
			if artifactKind(view) == kindPage { // pages are their own view
				http.Redirect(w, r, prefix+escapePath(view), http.StatusFound)
				return
			}
			notFound(view + " can't be shown as an artifact.")
		}
		return
	}
	if file == "" || strings.HasSuffix(file, "/") {
		file += "index.html"
	}
	data, f, err := g.chat.ProjectFileData(proj, convID, file)
	if err != nil {
		if file == "index.html" { // no index page: the main artifact, or a list of the files
			if views := artifactViews(proj); len(views) > 0 {
				if views[0].Kind == kindPage {
					http.Redirect(w, r, prefix+escapePath(views[0].Path), http.StatusFound)
					return
				}
				if g.renderArtifact(w, proj, convID, views[0].Path, prefix) {
					return
				}
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fileIndex(w, proj)
			return
		}
		notFound(file + " isn't in this version of the project.")
		return
	}
	w.Header().Set("Content-Type", previewType(f))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// previewType: web types for what browsers should run or show; everything
// else as plain text or a download.
func previewType(f chat.ProjectFile) string {
	ext := strings.ToLower(path.Ext(f.Path))
	if f.Binary {
		switch ext {
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".webp":
			return "image/webp"
		case ".ico":
			return "image/x-icon"
		case ".woff2":
			return "font/woff2"
		case ".woff":
			return "font/woff"
		case ".ttf":
			return "font/ttf"
		case ".mp3":
			return "audio/mpeg"
		case ".mp4":
			return "video/mp4"
		case ".wasm":
			return "application/wasm"
		}
		return "application/octet-stream"
	}
	switch ext {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json", ".map", ".webmanifest":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".xml":
		return "application/xml; charset=utf-8"
	}
	return "text/plain; charset=utf-8"
}

// fileIndex lists a version's files when it has no index.html.
func fileIndex(w io.Writer, p *chat.Project) {
	names := make([]string, 0, len(p.Files))
	for _, f := range p.Files {
		names = append(names, f.Path)
	}
	sort.Strings(names)
	fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><title>%s</title><style>body{font:15px/1.6 system-ui,sans-serif;margin:2rem;color:#223}a{color:#2E5C8A}</style><h1>%s <small>version %d</small></h1><ul>",
		html.EscapeString(p.Name), html.EscapeString(p.Name), p.Version)
	for _, n := range names {
		fmt.Fprintf(w, `<li><a href="%s">%s</a>`, html.EscapeString(escapePath(n)), html.EscapeString(n))
	}
	_, _ = io.WriteString(w, "</ul>")
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
