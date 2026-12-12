package netshare

import (
	"context"
	"encoding/binary"
	"math/rand/v2"
	"net"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	good := map[string]string{
		"": "", "/": "", "a/b": "a/b", "/a//b/": "a/b", `a\b.txt`: "a/b.txt", "./a/./b": "a/b", "Reports 2024/Q1.pdf": "Reports 2024/Q1.pdf",
	}
	for in, want := range good {
		got, err := Clean(in)
		if err != nil || got != want {
			t.Errorf("Clean(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../etc/passwd", "a/../../b", `a\..\..\b`, "C:/Windows", "file.txt:stream", "a\x00b", "a\nb", "what?", string(make([]byte, 1200))} {
		if got, err := Clean(in); err == nil {
			t.Errorf("Clean(%q) = %q; want an error", in, got)
		}
	}
}

func TestRefusesSpecialAddresses(t *testing.T) {
	for _, host := range []string{"169.254.169.254", "fe80::1", "0.0.0.0", "metadata.google.internal"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := Open(ctx, Config{Kind: SMB, Host: host, Share: "x"})
		cancel()
		if err == nil {
			t.Errorf("%s: connected", host)
		}
	}
	if _, err := Open(context.Background(), Config{Kind: "ftp", Host: "x"}); err == nil {
		t.Error("unknown kind opened")
	}
	if _, err := Open(context.Background(), Config{Kind: SMB, Host: "x", Root: "../up"}); err == nil {
		t.Error("a root going up opened")
	}
}

// A server that answers SMB with garbage: an error, not a crash or a hang.
func TestBadServer(t *testing.T) {
	for i, reply := range badReplies() {
		badServerCase(t, i, reply)
	}
}

func badReplies() [][]byte {
	out := [][]byte{{0, 0, 0, 8, 0xFE, 'S', 'M', 'B', 1, 2, 3, 4}}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 150 {
		n := 52 + rnd.IntN(300)
		b := make([]byte, 4+n)
		binary.BigEndian.PutUint32(b, uint32(n))
		for i := 4; i < len(b); i++ {
			b[i] = byte(rnd.Uint32())
		}
		copy(b[4:], []byte{0xFE, 'S', 'M', 'B', 64, 0})
		if n >= 80 && rnd.IntN(2) == 0 { // a negotiate response, mostly zeros: deeper parsing
			for i := 10; i < len(b); i++ {
				if rnd.IntN(4) > 0 {
					b[i] = 0
				}
			}
			b[4+12] = 0  // command: negotiate
			b[4+16] = 1  // flags: a response
			b[4+64] = 65 // structure size
		}
		out = append(out, b)
	}
	return out
}

func badServerCase(t *testing.T, i int, reply []byte) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 4096)
			if _, err := c.Read(buf); err != nil {
				t.Errorf("c.Read: %v", err)
			}
			if _, err := c.Write(reply); err != nil {
				t.Errorf("c.Write: %v", err)
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if fs, err := Open(ctx, Config{Kind: SMB, Host: "127.0.0.1", Port: port, Share: "x", User: "u", Password: "p"}); err == nil {
		fs.Close()
		t.Fatalf("case %d: garbage accepted", i)
	}
}
