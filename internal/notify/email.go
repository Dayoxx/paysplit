package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// SMTPSender sends mail through an SMTP server. Port 587 uses STARTTLS and
// port 465 uses TLS from the start. The password is never logged.
type SMTPSender struct {
	Host, Port, User, Password string
	From                       string // "PaySplit <noreply@yourdomain>"
}

func (s *SMTPSender) Send(ctx context.Context, to, subject, body string) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return errors.New("smtp: SMTP_FROM is not a valid address")
	}
	rcpt, err := mail.ParseAddress(to)
	if err != nil {
		return errors.New("smtp: recipient is not a valid address")
	}

	addr := net.JoinHostPort(s.Host, s.Port)
	tlsConf := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 10 * time.Second}

	var conn net.Conn
	if s.Port == "465" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConf}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: could not connect: %w", err)
	}

	deadline := time.Now().Add(20 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetDeadline(deadline)

	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: greeting failed: %w", err)
	}
	defer c.Close()

	if s.Port != "465" {
		if err := c.StartTLS(tlsConf); err != nil {
			return fmt.Errorf("smtp: STARTTLS failed: %w", err)
		}
	}
	if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, s.Host)); err != nil {
		return fmt.Errorf("smtp: login failed: %w", err)
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("smtp: sender refused: %w", err)
	}
	if err := c.Rcpt(rcpt.Address); err != nil {
		return fmt.Errorf("smtp: recipient refused: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp: data refused: %w", err)
	}
	if _, err := w.Write(buildMessage(s.From, rcpt.Address, subject, body, time.Now())); err != nil {
		return fmt.Errorf("smtp: write failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: message refused: %w", err)
	}
	c.Quit() // the message is already accepted, so a failure here does not matter
	return nil
}

// buildMessage makes a plain-text email. Control characters are stripped from the headers,
// so nothing a user typed can add a header (header injection).
func buildMessage(from, to, subject, body string, now time.Time) []byte {
	var b bytes.Buffer
	header := func(name, value string) { fmt.Fprintf(&b, "%s: %s\r\n", name, cleanHeader(value)) }
	header("From", from)
	header("To", to)
	header("Subject", mime.QEncoding.Encode("utf-8", cleanHeader(subject)))
	header("Date", now.Format(time.RFC1123Z))
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=UTF-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")

	w := quotedprintable.NewWriter(&b)
	w.Write([]byte(body))
	w.Close()
	return b.Bytes()
}

func cleanHeader(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}
