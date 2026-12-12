// Package mail sends plain-text email through an SMTP server: STARTTLS
// (usually port 587), implicit TLS (465), or unencrypted for a relay on the
// same machine or network. It uses only the standard library.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mcpserver/internal/netguard"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	SecuritySTARTTLS = "starttls"
	SecurityTLS      = "tls"
	SecurityNone     = "none"
)

// Config is the SMTP server and sender. Admins set it in the Lounge.
type Config struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // starttls, tls or none
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"` // never sent back to the browser
	From     string `json:"from"`               // sender address
	FromName string `json:"from_name,omitempty"`
	// BaseURL is the Lounge's address as people reach it, for links in
	// emails. Links are never built from the request's Host header, which
	// anyone can forge.
	BaseURL string `json:"base_url"`
	// SkipVerify accepts any TLS certificate. Only for a server on your own
	// network with a self-signed certificate.
	SkipVerify bool `json:"skip_verify,omitempty"`
}

// Validate checks the config and fills in defaults.
func (c *Config) Validate() error {
	if err := netguard.CheckHost(c.Host); err != nil {
		return err
	}
	c.Host = strings.TrimSpace(c.Host)
	if c.Host == "" || strings.ContainsAny(c.Host, " /:\r\n") {
		return errors.New("enter the SMTP server's host name, e.g. smtp.example.com")
	}
	switch c.Security {
	case "":
		c.Security = SecuritySTARTTLS
	case SecuritySTARTTLS, SecurityTLS, SecurityNone:
	default:
		return errors.New("security must be starttls, tls or none")
	}
	if c.Port == 0 {
		c.Port = map[string]int{SecuritySTARTTLS: 587, SecurityTLS: 465, SecurityNone: 25}[c.Security]
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("the port must be between 1 and 65535")
	}
	a, err := mail.ParseAddress(strings.TrimSpace(c.From))
	if err != nil || a.Name != "" {
		return errors.New("the sender must be a plain email address, e.g. lounge@example.com")
	}
	c.From = a.Address
	c.FromName = strings.TrimSpace(c.FromName)
	if strings.ContainsAny(c.FromName+c.Username+c.Password, "\r\n") || len(c.FromName) > 100 {
		return errors.New("names and passwords can't contain line breaks")
	}
	u, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the Lounge's address must look like https://lounge.example.com")
	}
	c.BaseURL = strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
	return nil
}

// Redacted is what admins see: everything but the password.
func (c Config) Redacted() map[string]any {
	return map[string]any{"host": c.Host, "port": c.Port, "security": c.Security, "username": c.Username,
		"has_password": c.Password != "", "from": c.From, "from_name": c.FromName, "base_url": c.BaseURL, "skip_verify": c.SkipVerify}
}

// Message is a plain-text email.
type Message struct {
	To      string
	ToName  string
	Subject string
	Text    string
}

// ValidAddress reports whether s is a single plain email address, and
// returns it in lowercase (how the Lounge stores and compares addresses).
func ValidAddress(s string) (string, bool) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil || a.Name != "" || len(a.Address) > 254 || strings.ContainsAny(a.Address, "\r\n") {
		return "", false
	}
	return strings.ToLower(a.Address), true
}

// Send delivers one message.
func Send(ctx context.Context, c Config, m Message) error {
	to, ok := ValidAddress(m.To)
	if !ok {
		return errors.New("that isn't a valid email address")
	}
	if strings.ContainsAny(m.Subject+m.ToName, "\r\n") {
		return errors.New("bad subject")
	}
	body, err := build(c, m, to)
	if err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	client, err := dial(ctx, c)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.Username != "" {
		if ok, _ := client.Extension("AUTH"); !ok {
			return errors.New("the SMTP server doesn't accept a login here; clear the username, or use STARTTLS or TLS")
		}
		// PlainAuth refuses to send the password without TLS (except to localhost).
		if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("the SMTP server didn't accept the login: %w", err)
		}
	}
	if err := client.Mail(c.From); err != nil {
		return fmt.Errorf("the SMTP server refused the sender %s: %w", c.From, err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("the SMTP server refused the recipient: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("the SMTP server didn't accept the message: %w", err)
	}
	return client.Quit()
}

func dial(ctx context.Context, c Config) (*smtp.Client, error) {
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: c.SkipVerify} //nolint:gosec // admin's explicit choice
	d := &net.Dialer{}
	var conn net.Conn
	var err error
	if c.Security == SecurityTLS {
		conn, err = (&tls.Dialer{NetDialer: d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("can't reach the SMTP server at %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(dl); err != nil {
			conn.Close()
			return nil, err
		}
	}
	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%s doesn't answer like an SMTP server: %w", addr, err)
	}
	if err := client.Hello(helloName(c)); err != nil {
		client.Close()
		return nil, err
	}
	if c.Security == SecuritySTARTTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			client.Close()
			return nil, errors.New("the SMTP server doesn't offer STARTTLS; try TLS (port 465)")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			client.Close()
			return nil, fmt.Errorf("STARTTLS failed (if the server uses a self-signed certificate, see the certificate option): %w", err)
		}
	}
	return client, nil
}

func helloName(c Config) string {
	if u, err := url.Parse(c.BaseURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}

func build(c Config, m Message, to string) ([]byte, error) {
	var b bytes.Buffer
	from := (&mail.Address{Name: c.FromName, Address: c.From}).String()
	rcpt := (&mail.Address{Name: m.ToName, Address: to}).String()
	id := make([]byte, 12)
	rand.Read(id)
	domain := c.From[strings.LastIndexByte(c.From, '@')+1:]
	for _, h := range [][2]string{
		{"From", from},
		{"To", rcpt},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
	} {
		fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
	}
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	text := strings.ReplaceAll(strings.ReplaceAll(m.Text, "\r\n", "\n"), "\n", "\r\n")
	if _, err := qp.Write([]byte(text)); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
