package s3

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

// LOUNGE_TEST_S3=host:port: rclone serve s3 --auth-key LOUNGEKEY,lounge-secret-123,
// with a bucket "files". A multipart upload of a file bigger than a part.
func TestLiveMultipart(t *testing.T) {
	addr := os.Getenv("LOUNGE_TEST_S3")
	if addr == "" {
		t.Skip("LOUNGE_TEST_S3 not set")
	}
	ep, _ := url.Parse("http://" + addr)
	c := &Client{Endpoint: ep, Bucket: "files", PathStyle: true, AccessKey: "LOUNGEKEY", SecretKey: "lounge-secret-123", HTTP: http.DefaultClient}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data := make([]byte, 2*PartSize+12345)
	rand.Read(data)
	if err := c.Upload(ctx, "big/file.bin", bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if _, err := c.GetTo(ctx, "big/file.bin", &got); err != nil || !bytes.Equal(got.Bytes(), data) {
		t.Fatalf("read back: %v (%d bytes)", err, got.Len())
	}
	if o, err := c.Head(ctx, "big/file.bin"); err != nil || o.Size != int64(len(data)) {
		t.Fatalf("head: %+v %v", o, err)
	}
	if err := c.Delete(ctx, "big/file.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Head(ctx, "big/file.bin"); !NotFound(err) {
		t.Fatalf("after delete: %v", err)
	}
}
