package tts

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"
)

func isWAV(b []byte) bool {
	return len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

type wavInfo struct {
	fmtChunk []byte // the "fmt " chunk body
	data     []byte
}

func parseWAV(b []byte) (wavInfo, error) {
	if !isWAV(b) {
		return wavInfo{}, errors.New("not a WAV file")
	}
	var w wavInfo
	for i := 12; i+8 <= len(b); {
		id := string(b[i : i+4])
		size := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		start, end := i+8, i+8+size
		if end > len(b) || size < 0 {
			if id == "data" { // some servers write a placeholder size; take the rest
				end = len(b)
			} else {
				return wavInfo{}, errors.New("truncated WAV")
			}
		}
		switch id {
		case "fmt ":
			w.fmtChunk = b[start:end]
		case "data":
			w.data = b[start:end]
		}
		i = end + (size & 1) // chunks are word-aligned
	}
	if len(w.fmtChunk) < 16 || w.data == nil {
		return wavInfo{}, errors.New("WAV is missing its format or data")
	}
	return w, nil
}

// JoinWAV concatenates WAV files with the same format, putting a short
// silence between them.
func JoinWAV(parts [][]byte, gap time.Duration) ([]byte, error) {
	if len(parts) == 1 {
		return parts[0], nil
	}
	var fmtChunk []byte
	var data bytes.Buffer
	for i, p := range parts {
		w, err := parseWAV(p)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			fmtChunk = w.fmtChunk
		} else {
			if !bytes.Equal(w.fmtChunk[:16], fmtChunk[:16]) {
				return nil, errors.New("audio pieces have different formats")
			}
			byteRate := binary.LittleEndian.Uint32(fmtChunk[8:12])
			blockAlign := int(binary.LittleEndian.Uint16(fmtChunk[12:14]))
			silence := int(float64(byteRate) * gap.Seconds())
			if blockAlign > 0 {
				silence -= silence % blockAlign
			}
			data.Write(make([]byte, silence))
		}
		data.Write(w.data)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(4+8+len(fmtChunk)+8+data.Len()))
	out.WriteString("WAVEfmt ")
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(fmtChunk)))
	out.Write(fmtChunk)
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, uint32(data.Len()))
	out.Write(data.Bytes())
	return out.Bytes(), nil
}

// Duration is how long a WAV plays, or 0 if it can't be read.
func Duration(b []byte) time.Duration {
	w, err := parseWAV(b)
	if err != nil || len(w.fmtChunk) < 16 {
		return 0
	}
	byteRate := binary.LittleEndian.Uint32(w.fmtChunk[8:12])
	if byteRate == 0 {
		return 0
	}
	return time.Duration(float64(len(w.data)) / float64(byteRate) * float64(time.Second))
}
