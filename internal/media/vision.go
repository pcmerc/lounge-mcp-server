package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
)

// Models see pictures as a JPEG at most 1024 pixels a side, upright and on
// white (no transparency): smaller, and readable by every vision model.
// The copy is made once and kept beside the picture (<id>.vision.jpg), as
// are notes about it: what a model saw in it (<id>.desc.txt) and the text
// read from it (<id>.text.txt).

// ErrNoVision is returned for pictures models can't be shown (clips).
var ErrNoVision = errors.New("this picture format can't be shown to a model")

// VisionJPEG is the copy of a conversation's picture shown to models.
func (s *Store) VisionJPEG(convID, id string) ([]byte, error) {
	src, ext, err := s.PicturePath(convID, id)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(filepath.Dir(src), id+".vision.jpg")
	if b, err := os.ReadFile(cache); err == nil {
		return b, nil
	}
	b, err := visionFrom(src, ext)
	if err != nil {
		return nil, err
	}
	_ = writeAtomic(cache, b)
	return b, nil
}

// visionFrom makes the copy of a picture file shown to models.
func visionFrom(src, ext string) ([]byte, error) {
	if ext == "mp4" || ext == "webm" {
		return nil, ErrNoVision
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if err := CheckPixels(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if ext == "jpg" {
		// Pictures kept before metadata was stripped still have their EXIF.
		if i := bytes.Index(data, []byte("Exif\x00\x00")); i >= 0 && i < 1<<16 {
			img = orient(img, exifOrientation(data[i+6:]))
		}
	}
	img = shrink(img, 1024)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, flatten(img), &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Description is what a model saw in a picture, "" if none was saved.
func (s *Store) Description(convID, id string) string {
	src, _, err := s.PicturePath(convID, id)
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(src), id+".desc.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SaveDescription keeps what a model saw in a picture, for later questions
// and for models that can't see.
func (s *Store) SaveDescription(convID, id, text string) error {
	src, _, err := s.PicturePath(convID, id)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(filepath.Dir(src), id+".desc.txt"), []byte(strings.TrimSpace(text)))
}

// writeAtomic writes a file whole or not at all.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// flatten draws a picture on white, so transparent parts don't turn black in
// a JPEG.
func flatten(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}

// shrink scales a picture down to at most max pixels a side (averaging
// the pixels each new one covers); smaller pictures are returned as they are.
func shrink(img image.Image, max int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return img
	}
	nw, nh := max, h*max/w
	if h > w {
		nw, nh = w*max/h, max
	}
	nw, nh = maxInt(nw, 1), maxInt(nh, 1)

	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0 := y * h / nh
		y1 := maxInt((y+1)*h/nh, y0+1)
		for x := 0; x < nw; x++ {
			x0 := x * w / nw
			x1 := maxInt((x+1)*w/nw, x0+1)
			var r, g, bl, a, n uint32
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4]
					r += uint32(p[0])
					g += uint32(p[1])
					bl += uint32(p[2])
					a += uint32(p[3])
					n++
				}
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			o[0], o[1], o[2], o[3] = uint8(r/n), uint8(g/n), uint8(bl/n), uint8(a/n)
		}
	}
	return dst
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// orient turns a picture upright by its EXIF orientation (2 to 8).
func orient(img image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	ow, oh := w, h
	if o >= 5 { // turned a quarter: width and height swap
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirrored
				dx, dy = w-1-x, y
			case 3: // upside down
				dx, dy = w-1-x, h-1-y
			case 4: // upside down, mirrored
				dx, dy = x, h-1-y
			case 5: // mirrored, turned left
				dx, dy = y, x
			case 6: // turned left: rotate right
				dx, dy = h-1-y, x
			case 7: // mirrored, turned right
				dx, dy = h-1-y, w-1-x
			default: // 8, turned right: rotate left
				dx, dy = y, w-1-x
			}
			out.Set(dx, dy, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// PictureText is the text read from a picture (by OCR), "" if none.
func (s *Store) PictureText(convID, id string) string {
	src, _, err := s.PicturePath(convID, id)
	if err != nil {
		return ""
	}
	return FileNote(src, ".text.txt")
}

// SavePictureText keeps the text read from a picture.
func (s *Store) SavePictureText(convID, id, text string) error {
	src, _, err := s.PicturePath(convID, id)
	if err != nil {
		return err
	}
	return SaveFileNote(src, ".text.txt", text)
}

// FileNote reads a note kept beside a file: the file's name without its
// extension, plus suffix (photo.png → photo.desc.txt).
func FileNote(src, suffix string) string {
	b, err := os.ReadFile(strings.TrimSuffix(src, filepath.Ext(src)) + suffix)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SaveFileNote keeps a note beside a file (see FileNote).
func SaveFileNote(src, suffix, text string) error {
	return writeAtomic(strings.TrimSuffix(src, filepath.Ext(src))+suffix, []byte(strings.TrimSpace(text)))
}
