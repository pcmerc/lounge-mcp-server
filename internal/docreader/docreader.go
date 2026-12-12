// Package docreader asks a document-reading server for a file's text: for
// scans (pictures of pages) and formats the Lounge doesn't read itself.
//
//   - Docling Serve (docling-project/docling-serve): POST /v1/convert/file,
//     Markdown out, with OCR and tables.
//   - Apache Tika Server: PUT /tika, plain text out, with Tesseract OCR when
//     the server has it (the -full images).
//
// Vision models (chat/docreaders.go) use RenderPages to turn PDF pages into
// pictures. Files are only sent, never run here; answers are size-limited.
package docreader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mcpserver/internal/docs"
)

const maxAnswer = 32 << 20 // bytes of a reader's answer

// Kinds of reader.
const (
	Docling = "docling"
	Tika    = "tika"
	Vision  = "vision"
)

// Server is a Docling or Tika server.
type Server struct {
	Kind     string
	URL      string // e.g. http://docling:5001
	APIKey   string // Docling's X-Api-Key, when it has one
	Language string // OCR language(s), Tesseract style: eng, eng+deu
	Timeout  time.Duration
}

func (s Server) client() *http.Client {
	t := s.Timeout
	if t <= 0 {
		t = 5 * time.Minute
	}
	return &http.Client{Timeout: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// CheckURL: an http(s) address with a host and nothing after the path.
func CheckURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("give the server's address, like http://docling:5001")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Read sends a file and returns its text.
func (s Server) Read(ctx context.Context, name string, data []byte) (string, error) {
	switch s.Kind {
	case Docling:
		return s.docling(ctx, name, data)
	case Tika:
		return s.tika(ctx, name, data)
	}
	return "", fmt.Errorf("docreader: unknown kind %q", s.Kind)
}

// Probe checks the server answers, and says what it is.
func (s Server) Probe(ctx context.Context) (string, error) {
	path := "/health"
	if s.Kind == Tika {
		path = "/version"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.URL+path, nil)
	if err != nil {
		return "", err
	}
	if s.APIKey != "" && s.Kind == Docling {
		req.Header.Set("X-Api-Key", s.APIKey)
	}
	c := s.client()
	c.Timeout = 15 * time.Second
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't reach %s: %w", s.URL, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("%s answered %s", s.URL, resp.Status)
	}
	if s.Kind == Tika {
		return strings.TrimSpace(string(b)), nil
	}
	return "Docling Serve", nil
}

func (s Server) docling(ctx context.Context, name string, data []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, safeName(name)))
	h.Set("Content-Type", "application/octet-stream")
	// The form is built in memory, where writes don't fail.
	fw, _ := mw.CreatePart(h)
	_, _ = fw.Write(data)
	for k, v := range map[string]string{"to_formats": "md", "do_ocr": "true", "md_page_break_placeholder": pageMark, "image_export_mode": "placeholder", "abort_on_error": "false"} {
		_ = mw.WriteField(k, v)
	}
	if s.Language != "" {
		for _, l := range strings.Split(s.Language, "+") {
			_ = mw.WriteField("ocr_lang", l)
		}
	}
	mw.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", s.URL+"/v1/convert/file", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	if s.APIKey != "" {
		req.Header.Set("X-Api-Key", s.APIKey)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("docling: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return "", fmt.Errorf("docling: %w", err)
	}
	if len(b) > maxAnswer {
		return "", errors.New("docling: the answer is too big")
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("docling answered %s: %s", resp.Status, clip(string(b), 300))
	}
	var out struct {
		Document struct {
			Markdown string `json:"md_content"`
		} `json:"document"`
		Status string `json:"status"`
		Errors []struct {
			Message string `json:"error_message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return "", fmt.Errorf("docling: unexpected answer: %w", err)
	}
	if out.Status != "" && out.Status != "success" && out.Status != "partial_success" {
		msg := out.Status
		if len(out.Errors) > 0 {
			msg += ": " + out.Errors[0].Message
		}
		return "", fmt.Errorf("docling: %s", msg)
	}
	return stripPlaceholders(out.Document.Markdown), nil
}

func (s Server) tika(ctx context.Context, name string, data []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "PUT", s.URL+"/tika", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	pdf := bytes.HasPrefix(data, []byte("%PDF-"))
	if pdf {
		req.Header.Set("Accept", "text/html") // pages are marked in HTML, not in plain text
	} else {
		req.Header.Set("Accept", "text/plain")
	}
	req.Header.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName(name)))
	req.Header.Set("X-Tika-PDFOcrStrategy", "auto") // OCR pages without text; ocr_only is much slower
	if s.Language != "" {
		req.Header.Set("X-Tika-OCRLanguage", s.Language)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("tika: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return "", fmt.Errorf("tika: %w", err)
	}
	if len(b) > maxAnswer {
		return "", errors.New("tika: the answer is too big")
	}
	switch resp.StatusCode {
	case 200, 204:
	case 415, 422:
		return "", errors.New("tika can't read this kind of file")
	default:
		return "", fmt.Errorf("tika answered %s", resp.Status)
	}
	if pdf {
		return tikaPages(string(b)), nil
	}
	return string(b), nil
}

// ---------------------------------------------------------------- pictures of pages

// pdftoppm (poppler-utils) turns PDF pages into pictures for vision models.
var pdftoppm = func() string { p, _ := exec.LookPath("pdftoppm"); return p }()

// CanRender: pdftoppm is installed.
func CanRender() bool { return pdftoppm != "" }

// RenderPages returns JPEGs of the given PDF pages (1-based), in order, at
// dpi (about 150 reads well and stays small).
func RenderPages(ctx context.Context, pdf []byte, pages []int, dpi int) (map[int][]byte, error) {
	if pdftoppm == "" {
		return nil, errors.New("pdftoppm isn't installed (poppler-utils), so PDF pages can't be shown to a vision model")
	}
	dir, err := os.MkdirTemp("", "lounge-pages-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, pdf, 0o600); err != nil {
		return nil, err
	}
	sort.Ints(pages)
	out := map[int][]byte{}
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		prefix := filepath.Join(dir, "p"+strconv.Itoa(p))
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		cmd := exec.CommandContext(cctx, pdftoppm, "-q", "-jpeg", "-jpegopt", "quality=85", "-r", strconv.Itoa(dpi),
			"-f", strconv.Itoa(p), "-l", strconv.Itoa(p), "-singlefile", in, prefix)
		err := cmd.Run()
		cancel()
		if err != nil {
			return out, fmt.Errorf("rendering page %d: %w", p, err)
		}
		b, err := os.ReadFile(prefix + ".jpg")
		if err != nil {
			return out, fmt.Errorf("rendering page %d: %w", p, err)
		}
		out[p] = b
	}
	return out, nil
}

// stripPlaceholders drops Docling's "<!-- image -->" markers.
// pageMark: what Docling puts between pages; it becomes a page break.
const pageMark = "<!-- lounge:page -->"

func stripPlaceholders(md string) string {
	md = strings.ReplaceAll(md, "<!-- image -->", "")
	md = strings.ReplaceAll(md, "\f", "") // only the marks below are page breaks
	md = strings.ReplaceAll(md, pageMark, "\f")
	return strings.Trim(md, " \t\n")
}

// tikaPages: Tika's HTML for a PDF has a <div class="page"> for each page;
// their text, with page breaks between.
func tikaPages(html string) string {
	parts := strings.Split(html, `<div class="page">`)
	if len(parts) < 2 {
		return docs.HTMLText(html)
	}
	pages := make([]string, 0, len(parts)-1)
	for _, p := range parts[1:] {
		pages = append(pages, strings.TrimSpace(strings.ReplaceAll(docs.HTMLText("<html><body><div>"+p), "\f", "")))
	}
	return strings.Join(pages, "\f")
}

func safeName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == 127 {
			return '_'
		}
		return r
	}, n)
	if n == "" || n == "." {
		n = "document"
	}
	return n
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
