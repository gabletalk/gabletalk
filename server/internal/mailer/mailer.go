// Package mailer sends mail through net/smtp.
package mailer

import (
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"server/internal/brand"
	"server/internal/config"
)

// Mailer sends plain-text messages.
type Mailer struct{ cfg config.SMTP }

// New returns a Mailer; check Configured() before use.
func New(cfg config.SMTP) *Mailer { return &Mailer{cfg: cfg} }

// Configured reports whether SMTP is set up.
func (m *Mailer) Configured() bool { return m.cfg.Configured() }

func clean(s string) string { return strings.NewReplacer("\r", "", "\n", "").Replace(s) }

// sender splits the configured sender into the envelope address (MAIL FROM) and the From header.
// SMTP_FROM may be a bare address or already carry a name ("Acme <no-reply@acme.com>"); a bare
// address gets the brand's email_from_name. Non-ASCII names are encoded (RFC 2047).
func sender(from, name string) (envelope, header string) {
	from = clean(strings.TrimSpace(from))
	a, err := mail.ParseAddress(from)
	if err != nil {
		return from, from // not parseable: pass it on as before and let the server judge it
	}
	if a.Name == "" {
		a.Name = clean(name)
	}
	if a.Name == "" {
		return a.Address, a.Address
	}
	return a.Address, a.String()
}

// header encodes a header value that is not plain ASCII (RFC 2047); ASCII stays as it is.
func header(s string) string { return mime.QEncoding.Encode("utf-8", clean(s)) }

// Send delivers one message.
func (m *Mailer) Send(to, subject, body string) error {
	if !m.Configured() {
		return errors.New("smtp not configured")
	}
	addr := net.JoinHostPort(m.cfg.Host, fmt.Sprint(m.cfg.Port))
	var c *smtp.Client
	var err error
	d := net.Dialer{Timeout: 15 * time.Second}
	switch m.cfg.TLS {
	case "tls":
		var conn *tls.Conn
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		c, err = smtp.NewClient(conn, m.cfg.Host)
	default:
		var conn net.Conn
		conn, err = d.Dial("tcp", addr)
		if err != nil {
			return err
		}
		c, err = smtp.NewClient(conn, m.cfg.Host)
	}
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if m.cfg.TLS == "starttls" {
		if err := c.StartTLS(&tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if m.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
			return err
		}
	}
	envelope, from := sender(m.cfg.From, brand.EmailFromName())
	if err := c.Mail(envelope); err != nil {
		return err
	}
	if err := c.Rcpt(clean(to)); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + from + "\r\nTo: " + clean(to) + "\r\nSubject: " + header(subject) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\n\r\n" + body
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
