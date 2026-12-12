// Package mailfake is a stand-in SMTP server for tests. It speaks just
// enough SMTP (EHLO, AUTH PLAIN, MAIL, RCPT, DATA) and keeps what it gets.
package mailfake

import (
	"bufio"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
)

type Message struct {
	From, To, Subject, Body string
	Auth                    string // user:pass, if it logged in
}

type Server struct {
	Host string
	Port int
	user string // required login, if set (RequireLogin)
	pass string
	mu   sync.Mutex
	msgs []Message
	ln   net.Listener
}

func New(t *testing.T) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{ln: ln, Host: "127.0.0.1"}
	s.Port = ln.Addr().(*net.TCPAddr).Port
	go s.serve()
	t.Cleanup(func() { ln.Close() })
	return s
}

// RequireLogin makes the server ask for this username and password.
func (s *Server) RequireLogin(user, pass string) {
	s.mu.Lock()
	s.user, s.pass = user, pass
	s.mu.Unlock()
}

// Messages returns what was received.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.msgs...)
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.session(c)
	}
}

func (s *Server) session(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(line string) { _, _ = io.WriteString(c, line+"\r\n") } // a client that left fails the next read
	say("220 fake ESMTP")
	var m Message
	s.mu.Lock()
	user, pass := s.user, s.pass
	s.mu.Unlock()
	authed := user == ""
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO", "HELO":
			say("250-fake")
			say("250 AUTH PLAIN")
		case "AUTH":
			parts := strings.Fields(line)
			if len(parts) < 3 {
				say("535 bad")
				continue
			}
			raw, _ := base64.StdEncoding.DecodeString(parts[2])
			f := strings.Split(string(raw), "\x00")
			if len(f) == 3 && (user == "" || (f[1] == user && f[2] == pass)) {
				authed, m.Auth = true, f[1]+":"+f[2]
				say("235 ok")
			} else {
				say("535 authentication failed")
			}
		case "MAIL":
			if !authed {
				say("530 authentication required")
				continue
			}
			m.From = strings.Trim(strings.TrimPrefix(line[5:], "FROM:"), "<> ")
			say("250 ok")
		case "RCPT":
			m.To = strings.Trim(strings.TrimPrefix(line[5:], "TO:"), "<> ")
			say("250 ok")
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			if msg, err := mail.ReadMessage(strings.NewReader(b.String())); err == nil {
				m.Subject, _ = new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
				body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
				m.Body = strings.ReplaceAll(string(body), "\r\n", "\n")
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, m)
			s.mu.Unlock()
			m = Message{Auth: m.Auth}
			say("250 queued")
		case "RSET", "NOOP":
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}
