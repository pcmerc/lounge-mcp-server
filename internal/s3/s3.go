// Package s3 is a small client for S3-compatible storage (AWS S3, MinIO,
// Backblaze B2, Wasabi, Cloudflare R2, Ceph, NAS boxes): listing, reading,
// writing and deleting objects, and multipart uploads for big files. Requests
// are signed with AWS Signature Version 4.
//
// It's written here rather than taken from an SDK so there's little code to
// trust: plain HTTPS, no redirects followed, a time limit on everything, and
// answers read up to a size limit.
package s3

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client reaches one bucket.
type Client struct {
	Endpoint  *url.URL // https://s3.us-east-1.amazonaws.com, http://minio:9000
	Region    string   // us-east-1 when empty
	Bucket    string
	PathStyle bool // endpoint/bucket/key (MinIO and most others) instead of bucket.endpoint/key
	AccessKey string
	SecretKey string
	HTTP      *http.Client
	now       func() time.Time
}

// Object is one object in a listing.
type Object struct {
	Key      string
	Size     int64
	Modified time.Time
}

// Error is what S3 said when a request failed.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("storage answered %d", e.Status)
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// NotFound: the object (or bucket) isn't there.
func NotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == 404 || e.Code == "NoSuchKey")
}

const (
	maxAnswer  = 8 << 20 // a listing or an error
	emptyHash  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	PartSize   = 16 << 20
	maxParts   = 10000
	timeFormat = "20060102T150405Z"
)

func (c *Client) region() string {
	if c.Region == "" {
		return "us-east-1"
	}
	return c.Region
}

// objectURL: the address of a key ("" for the bucket itself).
func (c *Client) objectURL(key string, q url.Values) *url.URL {
	u := *c.Endpoint
	base := strings.TrimRight(u.Path, "/")
	if c.PathStyle {
		u.Path = base + "/" + c.Bucket + "/" + key
		u.RawPath = escapePath(base) + "/" + escapePath(c.Bucket) + "/" + escapePath(key)
	} else {
		u.Host = c.Bucket + "." + u.Host
		u.Path = base + "/" + key
		u.RawPath = escapePath(base) + "/" + escapePath(key)
	}
	u.RawQuery = canonicalQuery(q)
	return &u
}

// escapePath escapes a path the way SigV4 wants (each byte but unreserved
// ones and "/").
func escapePath(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c == '/' || isUnreserved(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func escapeQuery(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~'
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, escapeQuery(k)+"="+escapeQuery(v))
		}
	}
	return strings.Join(parts, "&")
}

func hmacSHA(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// sign adds SigV4 headers to a request whose body hashes to payload.
func (c *Client) sign(req *http.Request, payload string) {
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	t := now().UTC()
	date := t.Format("20060102")
	req.Header.Set("X-Amz-Date", t.Format(timeFormat))
	req.Header.Set("X-Amz-Content-Sha256", payload)
	names := []string{"host"}
	for k := range req.Header {
		if lk := strings.ToLower(k); strings.HasPrefix(lk, "x-amz-") || lk == "content-type" || lk == "content-md5" || lk == "range" || lk == "date" {
			names = append(names, lk)
		}
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, n := range names {
		v := req.Host
		if v == "" {
			v = req.URL.Host
		}
		if n != "host" {
			v = strings.TrimSpace(req.Header.Get(n))
		}
		ch.WriteString(n + ":" + v + "\n")
	}
	signed := strings.Join(names, ";")
	canon := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery, ch.String(), signed, payload}, "\n")
	scope := date + "/" + c.region() + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + t.Format(timeFormat) + "\n" + scope + "\n" + sha([]byte(canon))
	k := hmacSHA([]byte("AWS4"+c.SecretKey), date)
	k = hmacSHA(k, c.region())
	k = hmacSHA(k, "s3")
	k = hmacSHA(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

// do sends a signed request; body is sent as it is (nil for none).
func (c *Client) do(ctx context.Context, method, key string, q url.Values, body []byte, hdr http.Header) (*http.Response, error) {
	u := c.objectURL(key, q)
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	req.URL = u // keep our escaping
	for k, vs := range hdr {
		req.Header[k] = vs
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	payload := emptyHash
	if body != nil {
		payload = sha(body)
	}
	c.sign(req, payload)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, readError(resp)
	}
	return resp, nil
}

func readError(resp *http.Response) error {
	e := &Error{Status: resp.StatusCode}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		e.Code = "Redirect"
		e.Message = "the storage sent the request elsewhere (check the region, the address, and path-style)"
		return e
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var x struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(b, &x) == nil {
		e.Code, e.Message = x.Code, x.Message
	}
	if e.Code == "" && resp.StatusCode == 404 {
		e.Code = "NoSuchKey"
	}
	if len(e.Message) > 300 {
		e.Message = e.Message[:300]
	}
	return e
}

// ---------------------------------------------------------------- objects

// List lists keys under prefix. With delim "/", folders come back as dirs
// (prefixes ending in /). At most max objects and folders.
func (c *Client) List(ctx context.Context, prefix, delim string, max int) (objs []Object, dirs []string, err error) {
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {"1000"}}
		if delim != "" {
			q.Set("delimiter", delim)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := c.do(ctx, "GET", "", q, nil, nil)
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if len(b) > maxAnswer {
			return nil, nil, errors.New("the listing is too big")
		}
		var x struct {
			Contents []struct {
				Key          string `xml:"Key"`
				Size         int64  `xml:"Size"`
				LastModified string `xml:"LastModified"`
			} `xml:"Contents"`
			CommonPrefixes []struct {
				Prefix string `xml:"Prefix"`
			} `xml:"CommonPrefixes"`
			IsTruncated           bool   `xml:"IsTruncated"`
			NextContinuationToken string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(b, &x); err != nil {
			return nil, nil, fmt.Errorf("couldn't read the listing: %w", err)
		}
		for _, o := range x.Contents {
			t, _ := time.Parse(time.RFC3339, o.LastModified)
			objs = append(objs, Object{Key: o.Key, Size: o.Size, Modified: t})
		}
		for _, p := range x.CommonPrefixes {
			dirs = append(dirs, p.Prefix)
		}
		if !x.IsTruncated || x.NextContinuationToken == "" || len(objs)+len(dirs) >= max {
			break
		}
		token = x.NextContinuationToken
	}
	if len(objs) > max {
		objs = objs[:max]
	}
	return objs, dirs, nil
}

// Head returns an object's size and time.
func (c *Client) Head(ctx context.Context, key string) (Object, error) {
	resp, err := c.do(ctx, "HEAD", key, nil, nil, nil)
	if err != nil {
		return Object{}, err
	}
	resp.Body.Close()
	t, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return Object{Key: key, Size: resp.ContentLength, Modified: t}, nil
}

// ErrTooBig: an object is over the size asked for.
var ErrTooBig = errors.New("the object is too big")

// Get reads an object, up to max bytes.
func (c *Client) Get(ctx context.Context, key string, max int64) ([]byte, error) {
	resp, err := c.do(ctx, "GET", key, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > max {
		return nil, ErrTooBig
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooBig
	}
	return b, nil
}

// GetTo copies an object to w (for big ones: backups).
func (c *Client) GetTo(ctx context.Context, key string, w io.Writer) (int64, error) {
	resp, err := c.do(ctx, "GET", key, nil, nil, nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return io.Copy(w, resp.Body)
}

// Put writes an object.
func (c *Client) Put(ctx context.Context, key string, data []byte, contentType string) error {
	hdr := http.Header{}
	if contentType != "" {
		hdr.Set("Content-Type", contentType)
	}
	resp, err := c.do(ctx, "PUT", key, nil, data, hdr)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Delete deletes an object.
func (c *Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, "DELETE", key, nil, nil, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Upload writes a big object from r in parts of PartSize (a multipart
// upload); size is r's length. A failed upload is aborted.
func (c *Client) Upload(ctx context.Context, key string, r io.Reader, size int64) (err error) {
	if size <= PartSize {
		b, err := io.ReadAll(io.LimitReader(r, PartSize+1))
		if err != nil {
			return err
		}
		return c.Put(ctx, key, b, "application/octet-stream")
	}
	if size/PartSize >= maxParts {
		return errors.New("that file is too big to upload")
	}
	resp, err := c.do(ctx, "POST", key, url.Values{"uploads": {""}}, nil, http.Header{"Content-Type": {"application/octet-stream"}})
	if err != nil {
		return err
	}
	var start struct {
		UploadID string `xml:"UploadId"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if xml.Unmarshal(b, &start) != nil || start.UploadID == "" {
		return errors.New("the storage didn't start the upload")
	}
	defer func() {
		if err != nil {
			actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if resp, aerr := c.do(actx, "DELETE", key, url.Values{"uploadId": {start.UploadID}}, nil, nil); aerr == nil {
				resp.Body.Close()
			}
		}
	}()
	type part struct {
		Number int    `xml:"PartNumber"`
		ETag   string `xml:"ETag"`
	}
	var parts []part
	buf := make([]byte, PartSize)
	for n := 1; ; n++ {
		k, rerr := io.ReadFull(r, buf)
		if k == 0 && (rerr == io.EOF || rerr == io.ErrUnexpectedEOF) {
			break
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF && rerr != io.EOF {
			return rerr
		}
		resp, err := c.do(ctx, "PUT", key, url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {start.UploadID}}, buf[:k], nil)
		if err != nil {
			return fmt.Errorf("part %d: %w", n, err)
		}
		resp.Body.Close()
		parts = append(parts, part{Number: n, ETag: resp.Header.Get("ETag")})
		if rerr != nil {
			break
		}
	}
	done, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []part   `xml:"Part"`
	}{Parts: parts})
	resp, err = c.do(ctx, "POST", key, url.Values{"uploadId": {start.UploadID}}, done, http.Header{"Content-Type": {"application/xml"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// A completion can fail with 200 and an error in the body.
	b, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if bytes.Contains(b, []byte("<Error>")) {
		var x struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		}
		_ = xml.Unmarshal(b, &x) // it failed either way; the code and message are extras
		return &Error{Status: 200, Code: x.Code, Message: x.Message}
	}
	return nil
}
