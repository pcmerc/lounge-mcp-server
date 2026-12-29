package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/ids"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// exifSegment is an APP1 segment with an orientation and a GPS pointer.
func exifSegment(orientation int) []byte {
	t := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x02")
	t = append(t, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(orientation), 0, 0)
	t = append(t, 0x88, 0x25, 0, 4, 0, 0, 0, 1, 0, 0, 0, 0x26) // GPS IFD pointer
	t = append(t, 0, 0, 0, 0)
	t = append(t, []byte("GPS-SECRET-LOCATION")...)
	payload := append([]byte("Exif\x00\x00"), t...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

func TestStripJPEGKeepsOrientationOnly(t *testing.T) {
	src := jpegOf(t, 30, 20)
	comment := []byte{0xFF, 0xFE, 0, 8, 'h', 'e', 'l', 'l', 'o', '!'}
	withMeta := append(append(append([]byte{0xFF, 0xD8}, exifSegment(6)...), comment...), src[2:]...)

	out := StripMetadata(withMeta, "jpg")
	if bytes.Contains(out, []byte("GPS-SECRET")) || bytes.Contains(out, []byte("hello!")) {
		t.Fatal("metadata survived")
	}
	i := bytes.Index(out, []byte("Exif\x00\x00"))
	if i < 0 || exifOrientation(out[i+6:]) != 6 {
		t.Fatalf("orientation lost (exif at %d)", i)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped JPEG doesn't decode: %v", err)
	}
	// Upright pictures get no EXIF at all.
	if out := StripMetadata(append(append([]byte{0xFF, 0xD8}, exifSegment(1)...), src[2:]...), "jpg"); bytes.Contains(out, []byte("Exif")) {
		t.Fatal("EXIF kept for orientation 1")
	}
	// Not a JPEG: unchanged.
	if out := StripMetadata([]byte("nope"), "jpg"); string(out) != "nope" {
		t.Fatal("non-JPEG changed")
	}
}

func TestStripPNGDropsText(t *testing.T) {
	src := pngOf(t, 4, 4)
	chunk := func(typ, data string) []byte {
		c := make([]byte, 4)
		binary.BigEndian.PutUint32(c, uint32(len(data)))
		c = append(c, typ+data...)
		return append(c, 0, 0, 0, 0) // CRC (not checked here)
	}
	// After IHDR (8 + 25 bytes).
	withText := append(append(append([]byte{}, src[:33]...), chunk("tEXt", "Author\x00Somebody")...), src[33:]...)
	out := StripMetadata(withText, "png")
	if bytes.Contains(out, []byte("Somebody")) || !bytes.Equal(out, src) {
		t.Fatal("tEXt chunk not removed cleanly")
	}
}

func TestWebP(t *testing.T) {
	// Extended (VP8X) with EXIF: 300×200.
	vp8x := []byte("VP8X\x0a\x00\x00\x00\x08\x00\x00\x00\x2b\x01\x00\xc7\x00\x00")
	exif := []byte("EXIF\x05\x00\x00\x00GPS!!\x00")
	body := append(append([]byte("WEBP"), vp8x...), exif...)
	riff := append([]byte("RIFF\x00\x00\x00\x00"), body...)
	binary.LittleEndian.PutUint32(riff[4:], uint32(len(body)))
	riff = append(riff, make([]byte, 8)...) // room for webpSize's minimum
	w, h, err := webpSize(riff)
	if err != nil || w != 300 || h != 200 {
		t.Fatalf("size %d×%d %v", w, h, err)
	}
	out := stripWebP(riff[:len(riff)-8])
	if bytes.Contains(out, []byte("GPS")) || out[20]&0x08 != 0 || int(binary.LittleEndian.Uint32(out[4:])) != len(out)-8 {
		t.Fatalf("EXIF chunk or flag kept: %q", out)
	}
	if ext, err := SniffPicture(riff); err != nil || ext != "webp" {
		t.Fatalf("sniff: %q %v", ext, err)
	}
}

func TestSniffing(t *testing.T) {
	heic := []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic")
	mov := []byte("\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00qt  ")
	for _, c := range []struct {
		data              []byte
		avatar, converted string
	}{
		{pngOf(t, 2, 2), "png", ""},
		{jpegOf(t, 2, 2), "jpg", ""},
		{[]byte("GIF89a......"), "gif", ""},
		{mov, "mp4", ""},
		{[]byte("\x1a\x45\xdf\xa3webm"), "webm", ""},
		{[]byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00"), "avif", ""},
		{heic, "", FormatHEIC},
		{[]byte("II*\x00rest"), "", FormatTIFF},
		{[]byte("<svg onload=alert(1)>"), "", ""},
	} {
		got, _ := SniffAvatar(c.data)
		if got != c.avatar || SniffConvertible(c.data) != c.converted {
			t.Errorf("%q: avatar %q, convertible %q", c.data[:8], got, SniffConvertible(c.data))
		}
	}
	if _, err := SniffAvatar([]byte("<svg>")); err != ErrAvatarType {
		t.Fatalf("svg: %v", err)
	}
	if _, err := SniffPicture(mov); err == nil {
		t.Fatal("clip accepted as a picture")
	}
	// HEIC without a converter (or not allowed) says how to share it instead.
	if _, err := Convert(heic); !errors.Is(err, ErrNoConverter) {
		t.Fatalf("heic: %v", err)
	}
}

func TestCheckPixels(t *testing.T) {
	for _, c := range []struct {
		w, h int
		ok   bool
	}{{1, 1, true}, {6000, 6000, true}, {0, 10, false}, {12001, 10, false}, {8000, 8000, false}} {
		if err := CheckPixels(c.w, c.h); (err == nil) != c.ok {
			t.Errorf("%d×%d: %v", c.w, c.h, err)
		}
	}
}

func TestCheckSpace(t *testing.T) {
	s := newStore(t)
	free, total, ok := s.Space()
	if !ok {
		t.Skip("free space can't be read here")
	}
	if err := s.CheckSpace(0); free > max(MinFree, int64(float64(total)*MinFreePercent/100)) && err != nil {
		t.Fatalf("plenty free: %v", err)
	}
	if err := s.CheckSpace(free); !errors.Is(err, ErrLowSpace) || !strings.Contains(err.Error(), "MB free") {
		t.Fatalf("filling the disk: %v", err)
	}
}

func TestUploadsAndNotes(t *testing.T) {
	s, conv := newStore(t), ids.New()
	up, err := s.SaveUpload(conv, pngOf(t, 1500, 500))
	if err != nil || up.Ext != "png" || up.Width != 1500 || up.Height != 500 {
		t.Fatalf("upload: %+v %v", up, err)
	}
	if _, err := s.SaveUpload("../x", pngOf(t, 2, 2)); err == nil {
		t.Fatal("bad conversation id accepted")
	}
	jpg, err := s.VisionJPEG(conv, up.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || cfg.Width != 1024 || cfg.Height != 341 {
		t.Fatalf("vision copy: %+v %v", cfg, err)
	}
	if err := s.SaveDescription(conv, up.ID, "  a grey square \n"); err != nil || s.Description(conv, up.ID) != "a grey square" {
		t.Fatalf("description: %v %q", err, s.Description(conv, up.ID))
	}
	if err := s.SavePictureText(conv, up.ID, "TOTAL 12.40"); err != nil || s.PictureText(conv, up.ID) != "TOTAL 12.40" {
		t.Fatal("picture text")
	}
	s.DeletePicture(conv, up.ID)
	if left, _ := filepath.Glob(filepath.Join(s.Dir(), conv, up.ID+"*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if _, err := s.VisionJPEG(conv, up.ID); err != ErrNotFound {
		t.Fatalf("deleted picture: %v", err)
	}

	// Clips are found like pictures but aren't shown to models.
	clip, err := s.SaveClip(conv, []byte("\x00\x00\x00\x18ftypisom"), "mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, ext, err := s.PicturePath(conv, clip); err != nil || ext != "mp4" {
		t.Fatalf("clip path: %s %v", ext, err)
	}
	if _, err := s.VisionJPEG(conv, clip); err != ErrNoVision {
		t.Fatalf("clip vision: %v", err)
	}
	if _, err := s.SaveClip(conv, nil, "png"); err == nil {
		t.Fatal("png clip accepted")
	}
}

func TestOrient(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.White) // top left
	out := orient(img, 6)      // rotate right: top left goes to top right
	if b := out.Bounds(); b.Dx() != 2 || b.Dy() != 3 {
		t.Fatalf("bounds %v", b)
	}
	if r, _, _, _ := out.At(1, 0).RGBA(); r != 0xffff {
		t.Fatal("pixel not moved to the top right")
	}
}

func TestDocs(t *testing.T) {
	s := newStore(t)
	for _, scope := range []string{ids.New(), "library/kai", "lab/ann", "mine/ann", "coll/x1"} {
		id, err := s.SaveDoc(scope, "pdf", []byte("%PDF-1.7"), "the text")
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		// A note beside it isn't mistaken for the original.
		p, kind, err := s.DocPath(scope, id)
		if err != nil || kind != "pdf" {
			t.Fatalf("%s: %s %v", scope, kind, err)
		}
		if err := SaveFileNote(p, ".desc.txt", "a form"); err != nil || FileNote(p, ".desc.txt") != "a form" {
			t.Fatal("file note")
		}
		if _, kind, _ := s.DocPath(scope, id); kind != "pdf" {
			t.Fatalf("after note: %s", kind)
		}
		if text, err := s.DocText(scope, id); err != nil || text != "the text" {
			t.Fatalf("text: %q %v", text, err)
		}
		s.DeleteDoc(scope, id)
		if _, err := s.DocText(scope, id); err != ErrNotFound {
			t.Fatalf("deleted: %v", err)
		}
	}
	txt, _ := s.SaveDoc("mine/bo", "txt", nil, "just text")
	if p, kind, err := s.DocPath("mine/bo", txt); err != nil || kind != "txt" || !strings.HasSuffix(p, ".txt") {
		t.Fatalf("txt doc: %s %s %v", p, kind, err)
	}
	for _, bad := range []string{"../etc", "library/../../x", "other/kai", ""} {
		if _, err := s.SaveDoc(bad, "txt", nil, "x"); err == nil {
			t.Errorf("scope %q accepted", bad)
		}
	}
	if _, err := s.SaveDoc("lab/ann", "../x", nil, "x"); err == nil {
		t.Fatal("bad kind accepted")
	}
	s.DeleteLab("ann")
	if _, err := os.Stat(filepath.Join(s.Dir(), "lab", "ann")); !os.IsNotExist(err) {
		t.Fatal("lab kept")
	}
}

func TestSealed(t *testing.T) {
	s, conv := newStore(t), ids.New()
	id, err := s.SaveSealed(conv, []byte("ciphertext"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SealedPath(conv, id); err != ErrNotFound {
		t.Fatal("pending file served before its message")
	}
	if err := s.CommitSealed(conv, id); err != nil {
		t.Fatal(err)
	}
	if p, err := s.SealedPath(conv, id); err != nil || !strings.Contains(p, filepath.Join(conv, "e2e")) {
		t.Fatalf("sealed path: %s %v", p, err)
	}
	if err := s.CommitSealed(conv, ids.New()); err != ErrNotFound {
		t.Fatal("committed a file that was never uploaded")
	}
	s.DeleteSealed(conv, id)
	if _, err := s.SealedPath(conv, id); err != ErrNotFound {
		t.Fatal("deleted file still there")
	}
}

func TestBlobsAndAudio(t *testing.T) {
	s, conv := newStore(t), ids.New()
	sha, err := s.SaveBlob(conv, []byte("package main\n"))
	if err != nil || len(sha) != 64 {
		t.Fatal(err)
	}
	if again, _ := s.SaveBlob(conv, []byte("package main\n")); again != sha {
		t.Fatal("same content, different blob")
	}
	if b, err := s.Blob(conv, sha); err != nil || string(b) != "package main\n" {
		t.Fatal("blob")
	}
	if _, err := s.Blob(conv, "../../etc/passwd"); err != ErrNotFound {
		t.Fatal("bad sha accepted")
	}

	msg := ids.New()
	key := msg + "-0123456789ab"
	if err := s.SaveAudio(conv, key, []byte("RIFF")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AudioPath(conv, key); err != nil {
		t.Fatal(err)
	}
	s.DeleteAudio(conv, msg)
	if _, err := s.AudioPath(conv, key); err != ErrNotFound {
		t.Fatal("audio not deleted")
	}
	if err := s.DeleteConversation(conv); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), conv)); !os.IsNotExist(err) {
		t.Fatal("conversation folder kept")
	}
}

func TestAvatars(t *testing.T) {
	s := newStore(t)
	name, err := s.SaveAvatar(pngOf(t, 8, 8))
	if err != nil || !IsAvatarName(name) || IsVideo(name) || AvatarType(name) != "image/png" {
		t.Fatalf("save: %q %v", name, err)
	}
	if _, err := s.AvatarPath(name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AvatarPath("../../etc/passwd"); err != ErrNotFound {
		t.Fatal("bad name accepted")
	}
	if err := CheckAvatar(append([]byte("GIF89a"), make([]byte, MaxAvatar)...)); err == nil {
		t.Fatal("oversized picture accepted")
	}

	// Pruning keeps what's in use and what's new.
	old, _ := s.SaveAvatar(pngOf(t, 4, 4))
	past := time.Now().Add(-48 * time.Hour)
	for _, n := range []string{name, old} {
		if err := os.Chtimes(filepath.Join(s.Dir(), "avatars", n), past, past); err != nil {
			t.Fatal(err)
		}
	}
	fresh, _ := s.SaveAvatar(pngOf(t, 5, 5))
	n, err := s.PruneAvatars(24*time.Hour, func(n string) bool { return n == name })
	if err != nil || n != 1 {
		t.Fatalf("pruned %d %v", n, err)
	}
	for n, want := range map[string]bool{name: true, old: false, fresh: true} {
		if _, err := s.AvatarPath(n); (err == nil) != want {
			t.Errorf("%s: kept=%v", n, err == nil)
		}
	}
	if err := s.DeleteAvatar(name); err != nil {
		t.Fatal(err)
	}
}

func TestSharedFiles(t *testing.T) {
	s, conv := newStore(t), ids.New()
	if _, err := s.SaveFile(conv, "a.zip", nil); err == nil {
		t.Fatal("kept an empty file")
	}
	for _, bad := range []string{"", "../x.zip", `a\b.zip`, "a\x00.zip"} {
		if _, err := s.SaveFile(conv, bad, []byte("x")); err == nil {
			t.Fatalf("kept a file named %q", bad)
		}
	}
	id, err := s.SaveFile(conv, "plans.zip", []byte("PK\x03\x04"))
	if err != nil {
		t.Fatal(err)
	}
	p, name, err := s.FilePath(conv, id)
	if err != nil || name != "plans.zip" || !strings.Contains(p, filepath.Join(conv, "files")) {
		t.Fatalf("file path: %s %q %v", p, name, err)
	}
	if _, _, err := s.FilePath(conv, "../"+id); err != ErrNotFound {
		t.Fatal("found a file by a bad id")
	}
	if _, _, err := s.FilePath(ids.New(), id); err != ErrNotFound {
		t.Fatal("found a file in another conversation")
	}
	s.DeleteFile(conv, id)
	if _, _, err := s.FilePath(conv, id); err != ErrNotFound {
		t.Fatal("deleted file still there")
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir(), conv, "files", "*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
