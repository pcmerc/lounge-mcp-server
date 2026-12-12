package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Pictures browsers can't show are converted when shared: TIFF and BMP to
// PNG here, iPhone (HEIC) photos to JPG with heif-convert (libheif) or
// ImageMagick, where the server has one and an admin allows HEIC.

// What SniffConvertible finds.
const (
	FormatTIFF = "tiff"
	FormatBMP  = "bmp"
	FormatHEIC = "heic"
)

// ErrNoConverter is returned for a HEIC photo when the server can't convert
// it.
var ErrNoConverter = errors.New("iPhone (HEIC) photos can't be read on this server; share it as JPG (on iPhone: Settings → Camera → Formats → Most Compatible)")

// SniffConvertible says whether data is a picture Convert turns into one
// browsers show (FormatTIFF, FormatBMP or FormatHEIC), or "".
func SniffConvertible(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")):
		return FormatTIFF
	case len(data) > 26 && bytes.HasPrefix(data, []byte("BM")) && binary.LittleEndian.Uint32(data[14:18]) >= 12:
		return FormatBMP
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		switch string(data[8:12]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return FormatHEIC
		}
	}
	return ""
}

// heicTool finds a HEIC converter once: its path and which kind it is
// ("heif-convert" or "magick"; ImageMagick 6 is called convert).
var heicTool = sync.OnceValues(func() (string, string) {
	if p, err := exec.LookPath("heif-convert"); err == nil {
		return p, "heif-convert"
	}
	if p, err := exec.LookPath("magick"); err == nil {
		return p, "magick"
	}
	if p, err := exec.LookPath("convert"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, p, "-version").Output(); err == nil && bytes.Contains(out, []byte("ImageMagick")) {
			return p, "magick"
		}
	}
	return "", ""
})

// heicToolOverride replaces heicTool in tests.
var heicToolOverride func() (string, string)

// HEICConverter names the HEIC converter this server has ("heif-convert" or
// "magick"), or "" for none.
func HEICConverter() string {
	_, name := heicPick()
	return name
}

func heicPick() (string, string) {
	if heicToolOverride != nil {
		return heicToolOverride()
	}
	return heicTool()
}

// HEICAllowed says whether HEIC photos may be converted (an admin setting;
// the chat service sets it). Off until then.
var HEICAllowed = func() bool { return false }

// Convert turns TIFF, BMP and HEIC pictures into PNG (TIFF, BMP) or JPG
// (HEIC); other data is returned as it is.
func Convert(data []byte) ([]byte, error) {
	switch SniffConvertible(data) {
	case FormatBMP, FormatTIFF:
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, errors.New("that picture looks damaged and couldn't be read")
		}
		if err := CheckPixels(cfg.Width, cfg.Height); err != nil {
			return nil, err
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, errors.New("that picture looks damaged and couldn't be read")
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	case FormatHEIC:
		return convertHEIC(data)
	}
	return data, nil
}

// convertHEIC converts a HEIC photo to JPG with the server's converter, in a
// temporary folder, with limits on its time and memory.
func convertHEIC(data []byte) ([]byte, error) {
	tool, name := heicPick()
	if tool == "" || !HEICAllowed() {
		return nil, ErrNoConverter
	}
	dir, err := os.MkdirTemp("", "lounge-heic-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in.heic"), filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if name == "heif-convert" {
		cmd = exec.CommandContext(ctx, tool, "-q", "90", in, out)
	} else {
		cmd = exec.CommandContext(ctx, tool,
			"-limit", "memory", "256MiB", "-limit", "map", "512MiB", "-limit", "disk", "1GiB", "-limit", "time", "30",
			"heic:"+in, "-strip", "jpg:"+out)
	}
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "MAGICK_TEMPORARY_PATH=" + dir}
	if _, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("converting the HEIC photo took too long")
		}
		return nil, errors.New("that HEIC photo couldn't be converted")
	}

	b, err := os.ReadFile(out)
	if err != nil {
		// heif-convert numbers the files of a photo with several pictures (out-1.jpg).
		matches, _ := filepath.Glob(filepath.Join(dir, "out*.jpg"))
		if len(matches) == 0 {
			return nil, errors.New("that HEIC photo couldn't be converted")
		}
		if b, err = os.ReadFile(matches[0]); err != nil {
			return nil, err
		}
	}
	if !bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) || len(b) > MaxUpload {
		return nil, errors.New("that HEIC photo couldn't be converted")
	}
	return b, nil
}

// VisionJPEGFile is VisionJPEG for a picture kept elsewhere (a document): the
// copy is cached beside it.
func VisionJPEGFile(src, ext string) ([]byte, error) {
	cache := src + ".vision.jpg"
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
