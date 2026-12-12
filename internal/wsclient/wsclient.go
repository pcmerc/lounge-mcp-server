// Package wsclient is a minimal WebSocket client (RFC 6455): enough for the
// speech servers that only speak WebSocket (Vosk, VibeVoice's realtime
// server). It sends masked frames, reassembles fragmented messages, answers
// pings and caps how much a server may send in one message.
package wsclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// ErrClosed is returned by Read when the server closed the connection
// normally (a close frame, or the connection ending between messages).
var ErrClosed = errors.New("the server closed the connection")

// MaxMessage is the most one message may hold (replies are JSON or short
// audio chunks).
const MaxMessage = 1 << 20

const (
	OpCont   = 0
	OpText   = 1
	OpBinary = 2
	OpClose  = 8
	OpPing   = 9
	OpPong   = 10
)

// Conn is one connection. Conn.Conn is the network connection underneath,
// for setting deadlines.
type Conn struct {
	Conn net.Conn
	r    *bufio.Reader
}

// Dial connects to a ws:// or wss:// address. The context's deadline, if
// any, also applies to everything sent and read afterwards.
func Dial(ctx context.Context, raw string) (*Conn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "wss" {
			host = net.JoinHostPort(u.Hostname(), "443")
		} else {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "wss" {
		tc := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = tc
	}
	if dl, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(dl); err != nil {
			conn.Close()
			return nil, err
		}
	}
	keyRaw := make([]byte, 16)
	rand.Read(keyRaw)
	key := base64.StdEncoding.EncodeToString(keyRaw)
	path := u.RequestURI()
	req, _ := http.NewRequest(http.MethodGet, "http://"+u.Host+path, nil)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	resp.Body.Close()
	sum := sha1.Sum([]byte(key + wsGUID))
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		conn.Close()
		return nil, fmt.Errorf("it didn't accept a WebSocket connection (HTTP %d); check the server type and address", resp.StatusCode)
	}
	return &Conn{Conn: conn, r: br}, nil
}

// Write sends one masked frame, as clients must.
func (w *Conn) Write(op byte, payload []byte) error {
	hdr := []byte{0x80 | op}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	hdr = append(hdr, mask...)
	out := make([]byte, len(hdr)+len(payload))
	copy(out, hdr)
	for i, c := range payload {
		out[len(hdr)+i] = c ^ mask[i%4]
	}
	_, err := w.Conn.Write(out)
	return err
}

// Read returns the next text or binary message, answering pings.
func (w *Conn) Read() ([]byte, error) {
	_, msg, err := w.ReadMessage()
	return msg, err
}

// ReadMessage is Read that also says whether the message is OpText or
// OpBinary.
func (w *Conn) ReadMessage() (byte, []byte, error) {
	var msg []byte
	kind := byte(0)
	for {
		var h [2]byte
		if _, err := io.ReadFull(w.r, h[:]); err != nil {
			if errors.Is(err, io.EOF) && len(msg) == 0 {
				return 0, nil, ErrClosed
			}
			return 0, nil, err
		}
		fin, op, masked := h[0]&0x80 != 0, h[0]&0x0F, h[1]&0x80 != 0
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return 0, nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return 0, nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > MaxMessage || uint64(len(msg))+n > MaxMessage {
			return 0, nil, errors.New("reply too large")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.r, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(w.r, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		switch op {
		case OpPing:
			if err := w.Write(OpPong, payload); err != nil {
				return 0, nil, err
			}
			continue
		case OpPong:
			continue
		case OpClose:
			return 0, nil, ErrClosed
		case OpText, OpBinary, OpCont:
			if op != OpCont {
				kind = op
			}
			msg = append(msg, payload...)
			if fin {
				return kind, msg, nil
			}
		default:
			return 0, nil, fmt.Errorf("unexpected WebSocket frame %d", op)
		}
	}
}

// Close says goodbye and closes the connection.
func (w *Conn) Close() {
	// Saying goodbye is a courtesy; the connection is closed either way.
	_ = w.Conn.SetDeadline(time.Now().Add(time.Second))
	_ = w.Write(OpClose, []byte{0x03, 0xE8}) // 1000: normal
	w.Conn.Close()
}
