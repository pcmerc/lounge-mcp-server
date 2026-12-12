package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"

	// Formats image.Decode and image.DecodeConfig read.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "mcpserver/internal/third_party/ximage/bmp"
	_ "mcpserver/internal/third_party/ximage/tiff"
	_ "mcpserver/internal/third_party/ximage/webp"

	"mcpserver/internal/ids"
)

// MaxUpload is the largest file people can share (pictures, documents,
// project files).
const MaxUpload = 20 << 20

// CheckPixels refuses pictures too large to decode safely (a small file can
// describe a huge picture), before anything decodes them.
func CheckPixels(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("that picture looks damaged and couldn't be read")
	}
	if w > 12000 || h > 12000 || w*h > 40_000_000 {
		return fmt.Errorf("that picture is too large (%d×%d); pictures can be up to 40 megapixels", w, h)
	}
	return nil
}

// Pictures and clips in a conversation, by extension, with their content
// types. PicturePath looks for them in this order.
var (
	pictureTypes = map[string]string{"png": "image/png", "jpg": "image/jpeg", "gif": "image/gif", "webp": "image/webp",
		"mp4": "video/mp4", "webm": "video/webm"}
	pictureExts = []string{"png", "jpg", "gif", "webp", "mp4", "webm"}
)

// PictureType is the content type for a picture or clip's extension ("" for
// one that isn't).
func PictureType(ext string) string { return pictureTypes[ext] }

// SniffPicture says what kind of picture data is (jpg, png, gif or webp), by
// its contents, not its name.
func SniffPicture(data []byte) (string, error) {
	ext, err := SniffAvatar(data)
	if err != nil {
		if err == ErrAvatarType {
			return "", errors.New("only JPG, PNG, GIF, WebP, TIFF, BMP and (where allowed) HEIC pictures can be shared")
		}
		return "", err
	}
	if ext == "mp4" || ext == "webm" || ext == "avif" {
		return "", errors.New("only JPG, PNG, GIF and WebP pictures can be shared")
	}
	return ext, nil
}

// Upload describes a saved picture.
type Upload struct {
	ID     string
	Ext    string
	Width  int
	Height int
	Bytes  int
}

// SaveUpload keeps a picture someone shared in a conversation: checked,
// converted to a format browsers show if needed, and without its metadata.
func (s *Store) SaveUpload(convID string, data []byte) (Upload, error) {
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return Upload{}, err
	}
	if !idRe.MatchString(convID) {
		return Upload{}, errors.New("media: bad conversation id")
	}
	if len(data) > MaxUpload {
		return Upload{}, errors.New("pictures can be up to 20 MB")
	}
	data, ext, w, h, err := CleanPicture(data)
	if err != nil {
		return Upload{}, err
	}
	folder := filepath.Join(s.dir, convID)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return Upload{}, err
	}
	id := ids.New()
	tmp, err := os.CreateTemp(folder, ".upload-*")
	if err != nil {
		return Upload{}, err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return Upload{}, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return Upload{}, err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(folder, id+"."+ext)); err != nil {
		os.Remove(tmp.Name())
		return Upload{}, err
	}
	return Upload{ID: id, Ext: ext, Width: w, Height: h, Bytes: len(data)}, nil
}

// CleanPicture checks a shared picture and readies it for keeping: TIFF,
// BMP and HEIC are converted, and metadata (location included) is removed.
// It returns the picture, its extension and its size.
func CleanPicture(data []byte) ([]byte, string, int, int, error) {
	if len(data) > MaxUpload {
		return nil, "", 0, 0, errors.New("pictures can be up to 20 MB")
	}
	data, err := Convert(data)
	if err != nil {
		return nil, "", 0, 0, err
	}
	if len(data) > MaxUpload {
		return nil, "", 0, 0, errors.New("that picture is over 20 MB once converted; save it as JPG first")
	}
	ext, err := SniffPicture(data)
	if err != nil {
		return nil, "", 0, 0, err
	}
	w, h, err := pictureSize(data, ext)
	if err != nil || w <= 0 || h <= 0 {
		return nil, "", 0, 0, errors.New("that picture looks damaged and couldn't be read")
	}
	if err := CheckPixels(w, h); err != nil {
		return nil, "", 0, 0, err
	}
	return StripMetadata(data, ext), ext, w, h, nil
}

// PicturePath finds a picture or clip of a conversation, and its extension.
func (s *Store) PicturePath(convID, id string) (string, string, error) {
	if !idRe.MatchString(convID) || !idRe.MatchString(id) {
		return "", "", ErrNotFound
	}
	for _, ext := range pictureExts {
		p := filepath.Join(s.dir, convID, id+"."+ext)
		if _, err := os.Stat(p); err == nil {
			return p, ext, nil
		}
	}
	return "", "", ErrNotFound
}

// pictureSize reads a picture's size from its header, without decoding it.
func pictureSize(data []byte, ext string) (int, int, error) {
	if ext == "webp" {
		return webpSize(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	return cfg.Width, cfg.Height, err
}

// webpSize reads the size of a WebP picture (lossy, lossless or extended).
func webpSize(b []byte) (int, int, error) {
	bad := errors.New("not a readable WebP")
	if len(b) < 30 {
		return 0, 0, bad
	}
	switch chunk := string(b[12:16]); chunk {
	case "VP8X":
		w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w + 1, h + 1, nil
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, bad
		}
		return int(binary.LittleEndian.Uint16(b[26:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:]) & 0x3fff), nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, bad
		}
		bits := binary.LittleEndian.Uint32(b[21:])
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, nil
	}
	return 0, 0, bad
}

// StripMetadata removes what a picture says about where and how it was
// taken (EXIF, XMP, IPTC, comments, text chunks), keeping how it's shown
// (a JPEG's rotation). Pictures it can't take apart are returned as they are.
func StripMetadata(data []byte, ext string) []byte {
	var out []byte
	switch ext {
	case "jpg":
		out = stripJPEG(data)
	case "png":
		out = stripPNG(data)
	case "webp":
		out = stripWebP(data)
	}
	if out == nil {
		return data
	}
	return out
}

// stripJPEG keeps a JPEG's segments up to its picture data, except APP1
// (EXIF, XMP), APP13 (IPTC) and comments, and adds back a minimal EXIF
// segment with the rotation alone.
func stripJPEG(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil
	}
	out := []byte{0xFF, 0xD8}
	orientation := 0
	var kept [][]byte
	i := 2
	for {
		if i+4 > len(b) || b[i] != 0xFF {
			return nil
		}
		marker := b[i+1]
		if marker == 0xDA { // start of scan: the picture data follows
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2 : i+4]))
		if n < 2 || i+2+n > len(b) {
			return nil
		}
		seg := b[i : i+2+n]
		payload := seg[4:]
		i += 2 + n
		if marker == 0xE1 {
			if orientation == 0 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
				orientation = exifOrientation(payload[6:])
			}
			continue
		}
		if marker == 0xED || marker == 0xFE {
			continue
		}
		kept = append(kept, seg)
	}
	// JFIF's APP0 must stay first; the rotation goes right after it.
	rest := kept
	if len(kept) > 0 && kept[0][1] == 0xE0 {
		out = append(out, kept[0]...)
		rest = kept[1:]
	}
	if orientation >= 2 && orientation <= 8 {
		out = append(out, orientationSegment(orientation)...)
	}
	for _, seg := range rest {
		out = append(out, seg...)
	}
	return append(out, b[i:]...)
}

// exifOrientation reads the orientation tag from EXIF data (a TIFF
// structure); 0 if there's none.
func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	off := int(bo.Uint32(t[4:8]))
	if off < 0 || off+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[off:]))
	for k := 0; k < n; k++ {
		e := off + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:e+2]) == 0x0112 {
			return int(bo.Uint16(t[e+8 : e+10]))
		}
	}
	return 0
}

// orientationSegment is an APP1 segment with EXIF holding only the
// orientation.
func orientationSegment(o int) []byte {
	payload := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08" + // big-endian TIFF, first directory at 8
		"\x00\x01" + // one entry
		"\x01\x12\x00\x03\x00\x00\x00\x01") // orientation, SHORT, one value
	payload = append(payload, byte(o>>8), byte(o), 0, 0, 0, 0, 0, 0) // the value, then no next directory
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

// stripPNG drops a PNG's metadata chunks (EXIF, text, time).
func stripPNG(b []byte) []byte {
	if len(b) < 8 || string(b[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil
	}
	out := append([]byte(nil), b[:8]...)
	for i := 8; i < len(b); {
		if i+12 > len(b) {
			return nil
		}
		n := int(binary.BigEndian.Uint32(b[i : i+4]))
		end := i + 12 + n
		if n < 0 || end > len(b) {
			return nil
		}
		switch string(b[i+4 : i+8]) {
		case "eXIf", "iTXt", "tEXt", "tIME", "zTXt":
		default:
			out = append(out, b[i:end]...)
		}
		i = end
	}
	return out
}

// stripWebP drops a WebP's EXIF and XMP chunks, and their flags in its VP8X
// header.
func stripWebP(b []byte) []byte {
	if len(b) < 20 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return nil
	}
	out := []byte("RIFF\x00\x00\x00\x00WEBP")
	vp8x := -1
	for i := 12; i < len(b); {
		if i+8 > len(b) {
			return nil
		}
		n := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		end := i + 8 + n + n&1 // chunks are padded to an even size
		if n < 0 || i+8+n > len(b) {
			return nil
		}
		if end > len(b) {
			end = len(b)
		}
		switch string(b[i : i+4]) {
		case "EXIF", "XMP ":
		case "VP8X":
			vp8x = len(out)
			out = append(out, b[i:end]...)
		default:
			out = append(out, b[i:end]...)
		}
		i = end
	}
	if vp8x >= 0 {
		out[vp8x+8] &^= 0x0C // the EXIF and XMP flags
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

// MaxClip is the largest video clip kept.
const MaxClip = 64 << 20

// SaveClip keeps a generated video clip (mp4 or webm, or an animated gif or
// webp) and returns its id. Clips are found with PicturePath, like pictures.
func (s *Store) SaveClip(convID string, data []byte, ext string) (string, error) {
	if err := s.CheckSpace(int64(len(data))); err != nil {
		return "", err
	}
	if !idRe.MatchString(convID) {
		return "", errors.New("media: bad conversation id")
	}
	if len(data) > MaxClip {
		return "", errors.New("the video is larger than 64 MB")
	}
	if _, ok := pictureTypes[ext]; !ok || ext == "png" || ext == "jpg" {
		return "", errors.New("media: unsupported clip format")
	}
	folder := filepath.Join(s.dir, convID)
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return "", err
	}
	id := ids.New()
	tmp, err := os.CreateTemp(folder, ".upload-*")
	if err != nil {
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(folder, id+"."+ext)); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return id, nil
}

// ReadPicture reads a conversation's picture (not a clip) and its size.
func (s *Store) ReadPicture(convID, id string) ([]byte, int, int, error) {
	p, ext, err := s.PicturePath(convID, id)
	if err != nil {
		return nil, 0, 0, err
	}
	if ext == "mp4" || ext == "webm" {
		return nil, 0, 0, errors.New("that's already a video")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, 0, 0, err
	}
	w, h, err := pictureSize(data, ext)
	if err != nil {
		return nil, 0, 0, err
	}
	return data, w, h, nil
}

// DeleteMedia removes a picture or clip and the notes kept beside it.
func (s *Store) DeleteMedia(convID, id string) {
	if !idRe.MatchString(convID) || !idRe.MatchString(id) {
		return
	}
	files, _ := filepath.Glob(filepath.Join(s.dir, convID, id+".*"))
	for _, f := range files {
		os.Remove(f)
	}
}

// DeletePicture removes a shared picture (see DeleteMedia).
func (s *Store) DeletePicture(convID, id string) { s.DeleteMedia(convID, id) }

// DeleteAudio removes the read-aloud audio of a message.
func (s *Store) DeleteAudio(convID, msgID string) {
	if !idRe.MatchString(convID) || !idRe.MatchString(msgID) {
		return
	}
	files, _ := filepath.Glob(filepath.Join(s.dir, convID, "audio-"+msgID+"-*.wav"))
	for _, f := range files {
		os.Remove(f)
	}
}
