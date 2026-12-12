package netshare

// S3-compatible buckets (AWS, MinIO, Backblaze B2, Wasabi, Cloudflare R2…)
// as shares: a "folder" is a key prefix ending in /.

import (
	"context"
	"errors"
	"path"
	"strings"

	"mcpserver/internal/s3"
)

type s3FS struct {
	c    *s3.Client
	root string // "" or "a/b"
}

// S3Client makes an S3 client from a share's settings (also for backups).
func S3Client(c Config) (*s3.Client, error) {
	u, err := CheckEndpoint(c.Endpoint)
	if err != nil {
		return nil, err
	}
	if c.Share == "" || strings.ContainsAny(c.Share, "/\\ ") {
		return nil, errors.New("the bucket's name is needed")
	}
	return &s3.Client{Endpoint: u, Region: c.Region, Bucket: c.Share, PathStyle: c.PathStyle,
		AccessKey: c.User, SecretKey: c.Password, HTTP: httpClient()}, nil
}

func openS3(ctx context.Context, c Config, root string) (FS, error) {
	cl, err := S3Client(c)
	if err != nil {
		return nil, err
	}
	f := &s3FS{c: cl, root: root}
	// Checks the bucket and the keys: one listing of the folder.
	if _, _, err := cl.List(ctx, f.prefix(""), "/", 1); err != nil {
		return nil, s3Explain(err)
	}
	return f, nil
}

func s3Explain(err error) error {
	var e *s3.Error
	if errors.As(err, &e) {
		switch e.Code {
		case "NoSuchBucket":
			return errors.New("that bucket doesn't exist (or is in another region)")
		case "InvalidAccessKeyId", "SignatureDoesNotMatch":
			return errors.New("the access key or secret is wrong: " + e.Error())
		case "AccessDenied":
			return errors.New("access denied: the key isn't allowed to list this bucket")
		}
	}
	return err
}

// prefix: the key prefix of a folder ("" or "a/b/").
func (f *s3FS) prefix(dir string) string {
	p := strings.Trim(path.Join(f.root, dir), "/")
	if p == "" || p == "." {
		return ""
	}
	return p + "/"
}

func (f *s3FS) key(p string) string { return strings.Trim(path.Join(f.root, p), "/") }

func (f *s3FS) List(ctx context.Context, dir string) (out []Entry, err error) {
	if dir, err = Clean(dir); err != nil {
		return nil, err
	}
	pre := f.prefix(dir)
	objs, dirs, err := f.c.List(ctx, pre, "/", MaxList)
	if err != nil {
		return nil, s3Explain(err)
	}
	for _, d := range dirs {
		name := strings.TrimSuffix(strings.TrimPrefix(d, pre), "/")
		if name != "" && !strings.Contains(name, "/") {
			out = append(out, Entry{Name: name, Dir: true})
		}
	}
	for _, o := range objs {
		name := strings.TrimPrefix(o.Key, pre)
		if name == "" || strings.Contains(name, "/") { // the folder's own marker
			continue
		}
		out = append(out, Entry{Name: name, Size: o.Size, Modified: o.Modified.UTC()})
	}
	if len(out) > MaxList {
		out = out[:MaxList]
	}
	return sortEntries(out), nil
}

func (f *s3FS) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	if p == "" {
		return Entry{Name: "", Dir: true}, nil
	}
	o, err := f.c.Head(ctx, f.key(p))
	if err == nil {
		return Entry{Name: path.Base(p), Size: o.Size, Modified: o.Modified.UTC()}, nil
	}
	if s3.NotFound(err) {
		if objs, dirs, lerr := f.c.List(ctx, f.prefix(p), "/", 1); lerr == nil && len(objs)+len(dirs) > 0 {
			return Entry{Name: path.Base(p), Dir: true}, nil
		}
		return Entry{}, errors.New("file does not exist")
	}
	return Entry{}, s3Explain(err)
}

func (f *s3FS) Read(ctx context.Context, p string, max int64) ([]byte, error) {
	p, err := Clean(p)
	if err != nil || p == "" {
		return nil, errors.New("that isn't a file's path")
	}
	b, err := f.c.Get(ctx, f.key(p), max)
	if errors.Is(err, s3.ErrTooBig) {
		return nil, ErrTooBig
	}
	if s3.NotFound(err) {
		return nil, errors.New("file does not exist")
	}
	return b, s3Explain(err)
}

func (f *s3FS) Write(ctx context.Context, p string, data []byte) error {
	p, err := Clean(p)
	if err != nil || p == "" {
		return errors.New("that isn't a file's path")
	}
	return s3Explain(f.c.Put(ctx, f.key(p), data, ""))
}

// Mkdir: S3 has no folders; one appears with its first file.
func (f *s3FS) Mkdir(ctx context.Context, p string) error {
	_, err := Clean(p)
	return err
}

func (f *s3FS) Close() error {
	f.c.HTTP.CloseIdleConnections()
	return nil
}
