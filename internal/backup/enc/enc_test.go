package enc

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func TestEncryptRoundTrip(t *testing.T) {
	const pass = "correct horse battery staple"
	for _, n := range []int{0, 1, encChunk - 1, encChunk, encChunk + 1, 3*encChunk + 12345} {
		data := make([]byte, n)
		rand.Read(data)
		var enc bytes.Buffer
		if err := encrypt(&enc, bytes.NewReader(data), pass, 100_000); err != nil {
			t.Fatal(err)
		}
		if int64(enc.Len()) != EncryptedSize(int64(n)) {
			t.Fatalf("%d bytes: size %d, predicted %d", n, enc.Len(), EncryptedSize(int64(n)))
		}
		var dec bytes.Buffer
		if err := Decrypt(&dec, bytes.NewReader(enc.Bytes()), pass); err != nil || !bytes.Equal(dec.Bytes(), data) {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if n < encChunk+1 {
			continue
		}
		e := enc.Bytes()
		bad := map[string][]byte{
			"wrong passphrase": nil,
			"cut at a chunk":   e[:headerLen+encChunk+16],
			"cut short":        e[:len(e)-1],
			"a byte flipped":   flip(e, len(e)/2),
			"header changed":   flip(e, len(encMagic)+2),
		}
		if len(e) >= headerLen+2*(encChunk+16) {
			bad["chunks swapped"] = swap(e)
		}
		for what, b := range bad {
			p := pass
			if b == nil {
				b, p = e, "wrong horse battery staple"
			}
			var out bytes.Buffer
			if err := Decrypt(&out, bytes.NewReader(b), p); !errors.Is(err, ErrPassphrase) {
				t.Errorf("%d bytes, %s: %v", n, what, err)
			}
		}
	}
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader([]byte("not a backup at all, really")), pass); err == nil {
		t.Fatal("decrypted something else")
	}
	if CheckPassphrase("short") == nil || CheckPassphrase("four words are enough here") != nil {
		t.Fatal("passphrase check")
	}
}

func flip(b []byte, i int) []byte {
	c := append([]byte(nil), b...)
	c[i] ^= 1
	return c
}

// swap: the first two chunks change places.
func swap(b []byte) []byte {
	c := append([]byte(nil), b...)
	size := encChunk + 16
	a, d := c[headerLen:headerLen+size], c[headerLen+size:headerLen+2*size]
	tmp := append([]byte(nil), a...)
	copy(a, d)
	copy(d, tmp)
	return c
}
