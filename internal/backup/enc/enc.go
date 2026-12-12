package enc

// Package enc encrypts backups, for copies kept off this server (S3): AES-256-GCM in
// 1 MB chunks, with a key made from a passphrase (PBKDF2-SHA256), so the
// storage provider never sees what's inside, and a copy can be restored on
// a new server with the passphrase alone.
//
// The file: a header (magic, salt, iterations, nonce prefix), then chunks,
// each sealed with a nonce of the prefix, its number and whether it's the
// last, and the header as associated data: chunks can't be reordered,
// dropped, cut off at the end or moved to another file without it showing.

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
)

const (
	encMagic      = "LOUNGE-BACKUP-ENC1\n"
	encChunk      = 1 << 20
	EncIterations = 600_000
	EncSuffix     = ".enc"
	headerLen     = len(encMagic) + 16 + 4 + 7
)

// ErrPassphrase: the passphrase is wrong, or the file was changed.
var ErrPassphrase = errors.New("the passphrase is wrong, or the file was changed or cut short")

// IsEncrypted: a file starts like an encrypted backup.
func IsEncrypted(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, len(encMagic))
	_, err = io.ReadFull(f, b)
	return err == nil && string(b) == encMagic
}

// CheckPassphrase: long enough to stand up to guessing.
func CheckPassphrase(p string) error {
	if len([]rune(strings.TrimSpace(p))) < 12 {
		return errors.New("the backup passphrase needs at least 12 characters (a few words is good)")
	}
	if len(p) > 1024 {
		return errors.New("that passphrase is too long")
	}
	return nil
}

func encKey(pass string, salt []byte, iter int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, pass, salt, iter, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkNonce(prefix []byte, n uint32, last bool) []byte {
	nonce := make([]byte, 12)
	copy(nonce, prefix)
	binary.BigEndian.PutUint32(nonce[7:], n)
	if last {
		nonce[11] = 1
	}
	return nonce
}

// Encrypt writes r to w encrypted with the passphrase.
func Encrypt(w io.Writer, r io.Reader, pass string) error {
	return encrypt(w, r, pass, EncIterations)
}

func encrypt(w io.Writer, r io.Reader, pass string, iter int) error {
	hdr := make([]byte, 0, headerLen)
	hdr = append(hdr, encMagic...)
	salt := make([]byte, 16)
	prefix := make([]byte, 7)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	if _, err := rand.Read(prefix); err != nil {
		return err
	}
	hdr = append(hdr, salt...)
	hdr = binary.BigEndian.AppendUint32(hdr, uint32(iter))
	hdr = append(hdr, prefix...)
	aead, err := encKey(pass, salt, iter)
	if err != nil {
		return err
	}
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, encChunk)
	buf := make([]byte, encChunk)
	out := make([]byte, 0, encChunk+aead.Overhead())
	for n := uint32(0); ; n++ {
		if n == 1<<24-1 {
			return errors.New("the backup is too big to encrypt") // 16 TB
		}
		k, err := io.ReadFull(br, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		last := false
		if err != nil {
			last = true
		} else if _, perr := br.Peek(1); perr == io.EOF {
			last = true
		}
		out = aead.Seal(out[:0], chunkNonce(prefix, n, last), buf[:k], hdr)
		if _, err := w.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// Decrypt writes what r holds, decrypted, to w. Nothing that fails the
// check is written: a wrong passphrase stops at the first chunk.
func Decrypt(w io.Writer, r io.Reader, pass string) error {
	hdr := make([]byte, headerLen)
	if _, err := io.ReadFull(r, hdr); err != nil || !bytes.HasPrefix(hdr, []byte(encMagic)) {
		return errors.New("that isn't an encrypted Lounge backup")
	}
	salt := hdr[len(encMagic) : len(encMagic)+16]
	iter := binary.BigEndian.Uint32(hdr[len(encMagic)+16:])
	prefix := hdr[len(encMagic)+20:]
	if iter < 100_000 || iter > 10_000_000 {
		return errors.New("that file's settings aren't ones the Lounge makes")
	}
	aead, err := encKey(pass, salt, int(iter))
	if err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, encChunk+aead.Overhead())
	buf := make([]byte, encChunk+aead.Overhead())
	out := make([]byte, 0, encChunk)
	for n := uint32(0); ; n++ {
		k, err := io.ReadFull(br, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		last := err != nil
		if !last {
			if _, perr := br.Peek(1); perr == io.EOF {
				last = true
			}
		}
		out, err = aead.Open(out[:0], chunkNonce(prefix, n, last), buf[:k], hdr)
		if err != nil {
			return ErrPassphrase
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// EncryptedSize: how big n bytes are once encrypted.
func EncryptedSize(n int64) int64 {
	chunks := (n + encChunk - 1) / encChunk
	if chunks == 0 {
		chunks = 1
	}
	return int64(headerLen) + n + chunks*16
}

// DecryptTo decrypts r into the file dst, only left there when it worked.
func DecryptTo(dst string, r io.Reader, pass string) error {
	return writeAtomically(dst, func(w io.Writer) error { return Decrypt(w, r, pass) })
}

// EncryptFile encrypts src into dst (made with 0600).
func EncryptFile(src, dst, pass string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeAtomically(dst, func(w io.Writer) error { return Encrypt(w, in, pass) })
}

// DecryptFile decrypts src into dst; dst is only left there when it worked.
func DecryptFile(src, dst, pass string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeAtomically(dst, func(w io.Writer) error { return Decrypt(w, in, pass) })
}

func writeAtomically(dst string, fn func(io.Writer) error) error {
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	err = fn(bw)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
