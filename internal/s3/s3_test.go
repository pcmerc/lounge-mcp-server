package s3

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The examples in AWS's "Signature Version 4 (Authorization header)" guide
// for S3: an independent check of the signing.
func TestSignAWSExamples(t *testing.T) {
	ep, _ := url.Parse("https://s3.amazonaws.com")
	c := &Client{Endpoint: ep, Region: "us-east-1", Bucket: "examplebucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		now: func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }}
	cases := []struct {
		name, method, key string
		q                 url.Values
		hdr               map[string]string
		payload           string
		want              string
	}{
		{"GET object", "GET", "test.txt", nil, map[string]string{"Range": "bytes=0-9"}, emptyHash,
			"f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		{"PUT object", "PUT", "test$file.text", nil, map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"},
			"44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			"98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"},
		{"GET lifecycle", "GET", "", url.Values{"lifecycle": {""}}, nil, emptyHash,
			"fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		{"list objects", "GET", "", url.Values{"max-keys": {"2"}, "prefix": {"J"}}, nil, emptyHash,
			"34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	}
	for _, tc := range cases {
		u := c.objectURL(tc.key, tc.q)
		req, _ := http.NewRequest(tc.method, u.String(), nil)
		req.URL = u
		for k, v := range tc.hdr {
			req.Header.Set(k, v)
		}
		c.sign(req, tc.payload)
		if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+tc.want) {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}

func TestObjectURL(t *testing.T) {
	ep, _ := url.Parse("http://minio:9000")
	c := &Client{Endpoint: ep, Bucket: "files", PathStyle: true}
	if got := c.objectURL("a b/ü+x.pdf", nil).String(); got != "http://minio:9000/files/a%20b/%C3%BC%2Bx.pdf" {
		t.Fatal(got)
	}
	c.PathStyle = false
	if got := c.objectURL("k", url.Values{"prefix": {"a/b"}}).String(); got != "http://files.minio:9000/k?prefix=a%2Fb" {
		t.Fatal(got)
	}
}
