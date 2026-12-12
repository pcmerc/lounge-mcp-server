package netshare

// WebDAV (Nextcloud, ownCloud, NAS web shares, Apache/nginx DAV) as shares:
// PROPFIND to list, GET, PUT and MKCOL, with basic authentication (only over
// https, or http on your own network: see CheckEndpoint).

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type davFS struct {
	base   *url.URL // the endpoint plus the root folder
	user   string
	pass   string
	client *http.Client
}

func openWebDAV(ctx context.Context, c Config, root string) (FS, error) {
	u, err := CheckEndpoint(c.Endpoint)
	if err != nil {
		return nil, err
	}
	b := *u
	b.Path = strings.TrimRight(u.Path, "/") + "/" + root
	f := &davFS{base: &b, user: c.User, pass: c.Password, client: httpClient()}
	e, err := f.Stat(ctx, "")
	if err != nil {
		return nil, err
	}
	if !e.Dir {
		return nil, errors.New("that address is a file, not a folder")
	}
	return f, nil
}

func (f *davFS) url(p string, dir bool) string {
	u := *f.base
	full := strings.TrimRight(u.Path, "/")
	if p != "" {
		full += "/" + p
	}
	if dir {
		full += "/"
	}
	u.Path = full
	u.RawPath = ""
	return u.String() // escapes each segment
}

func (f *davFS) do(ctx context.Context, method, u string, body []byte, hdr map[string]string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if f.user != "" || f.pass != "" {
		req.SetBasicAuth(f.user, f.pass)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, davError(resp.StatusCode)
	}
	return resp, nil
}

func davError(code int) error {
	switch {
	case code == 401:
		return errors.New("the user name or password is wrong")
	case code == 403:
		return errors.New("access denied")
	case code == 404:
		return errors.New("file does not exist")
	case code >= 300 && code < 400:
		return errors.New("the server sent the request elsewhere: check the address (with or without a / at the end, http or https)")
	case code == 507:
		return errors.New("the server is out of space")
	}
	return fmt.Errorf("the server answered %d", code)
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`

type davResponse struct {
	Href     string `xml:"href"`
	Propstat []struct {
		Prop struct {
			Type struct {
				Collection *struct{} `xml:"collection"`
			} `xml:"resourcetype"`
			Length   int64  `xml:"getcontentlength"`
			Modified string `xml:"getlastmodified"`
		} `xml:"prop"`
		Status string `xml:"status"`
	} `xml:"propstat"`
}

func (f *davFS) propfind(ctx context.Context, p string, depth string) ([]davResponse, error) {
	resp, err := f.do(ctx, "PROPFIND", f.url(p, depth == "1"), []byte(propfindBody),
		map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8"})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 16<<20 {
		return nil, errors.New("the folder's listing is too big")
	}
	var ms struct {
		Responses []davResponse `xml:"response"`
	}
	if err := xml.Unmarshal(b, &ms); err != nil {
		return nil, errors.New("the server's answer isn't WebDAV (is the address right?)")
	}
	return ms.Responses, nil
}

func davEntry(r davResponse) Entry {
	e := Entry{}
	for _, ps := range r.Propstat {
		if ps.Status != "" && !strings.Contains(ps.Status, " 200") {
			continue
		}
		if ps.Prop.Type.Collection != nil {
			e.Dir = true
		}
		if ps.Prop.Length > 0 {
			e.Size = ps.Prop.Length
		}
		if t, err := http.ParseTime(ps.Prop.Modified); err == nil {
			e.Modified = t.UTC()
		} else if t, err := time.Parse(time.RFC3339, ps.Prop.Modified); err == nil {
			e.Modified = t.UTC()
		}
	}
	return e
}

// hrefPath: an href's path, unescaped, without a trailing slash.
func hrefPath(h string) string {
	if u, err := url.Parse(h); err == nil {
		h = u.Path
	}
	return strings.TrimRight(h, "/")
}

func (f *davFS) List(ctx context.Context, dir string) (out []Entry, err error) {
	if dir, err = Clean(dir); err != nil {
		return nil, err
	}
	rs, err := f.propfind(ctx, dir, "1")
	if err != nil {
		return nil, err
	}
	self := hrefPath(f.url(dir, false))
	for _, r := range rs {
		hp := hrefPath(r.Href)
		if hp == self || hp == "" {
			continue
		}
		name := path.Base(hp)
		if name == "" || name == "." || name == "/" || strings.ContainsAny(name, "/\\") {
			continue
		}
		e := davEntry(r)
		e.Name = name
		out = append(out, e)
		if len(out) >= MaxList {
			break
		}
	}
	return sortEntries(out), nil
}

func (f *davFS) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	rs, err := f.propfind(ctx, p, "0")
	if err != nil {
		return Entry{}, err
	}
	if len(rs) == 0 {
		return Entry{}, errors.New("file does not exist")
	}
	e := davEntry(rs[0])
	e.Name = path.Base("/" + p)
	return e, nil
}

func (f *davFS) Read(ctx context.Context, p string, max int64) ([]byte, error) {
	p, err := Clean(p)
	if err != nil || p == "" {
		return nil, errors.New("that isn't a file's path")
	}
	resp, err := f.do(ctx, "GET", f.url(p, false), nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > max {
		return nil, ErrTooBig
	}
	return readAll(resp.Body, max)
}

func (f *davFS) Write(ctx context.Context, p string, data []byte) error {
	p, err := Clean(p)
	if err != nil || p == "" {
		return errors.New("that isn't a file's path")
	}
	resp, err := f.do(ctx, "PUT", f.url(p, false), data, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (f *davFS) Mkdir(ctx context.Context, p string) error {
	p, err := Clean(p)
	if err != nil || p == "" {
		return errors.New("that isn't a folder's path")
	}
	cur := ""
	for _, part := range strings.Split(p, "/") {
		cur = path.Join(cur, part)
		if e, err := f.Stat(ctx, cur); err == nil {
			if !e.Dir {
				return fmt.Errorf("%s is a file", cur)
			}
			continue
		}
		resp, err := f.do(ctx, "MKCOL", f.url(cur, true), nil, nil)
		if err != nil {
			return err
		}
		resp.Body.Close()
	}
	return nil
}

func (f *davFS) Close() error {
	f.client.CloseIdleConnections()
	return nil
}
