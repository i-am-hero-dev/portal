// Package provider contains auth provider implementations including SMTP email sending.
package provider

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/pkg/email"
	"iamhero.dev/pkg/outcall"
)

var _ auth.EmailSender = (*SMTPSender)(nil)

// SMTPSender sends emails via SMTP. Used for magic link authentication.
type SMTPSender struct {
	host     string
	port     int
	username string
	password string
	from     string
	fromName string
}

// NewSMTPSender creates an SMTP sender from config.
// Returns nil if SMTP is not configured.
func NewSMTPSender(cfg config.SMTPConfig) *SMTPSender {
	if !cfg.IsConfigured() {
		return nil
	}
	return &SMTPSender{
		host:     cfg.Host,
		port:     cfg.Port,
		username: cfg.Username,
		password: cfg.Password,
		from:     cfg.FromAddress,
		fromName: cfg.FromName,
	}
}

// headerSafe turns CR and LF into spaces so a value cannot start a new
// header line (SMTP header injection, HERO-342).
func headerSafe(v string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(v)
}

// Send sends an email via SMTP.
// Validates the recipient address to prevent SMTP header injection.
func (s *SMTPSender) Send(ctx context.Context, to, subject, body string) error {
	if err := email.Validate(to); err != nil {
		return fmt.Errorf("invalid recipient: %w", err)
	}

	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	smtpAuth := smtp.PlainAuth("", s.username, s.password, s.host)

	msg := s.buildMessage(to, subject, body)

	// One outbound line: host and size only, the recipient is never logged.
	call := outcall.Start(ctx, outcall.DefaultLogger(), "smtp", "send", 0)
	err := sendSMTP(ctx, addr, s.host, smtpAuth, s.from, to, msg)
	call.End(err, zap.String("host", s.host), zap.Int("req_bytes", len(msg)))
	if err != nil {
		return fmt.Errorf("send email %s: %w", auth.EmailHash(to), err)
	}
	return nil
}

// sendSMTP caps the entire SMTP exchange, including connect, SMTP greeting,
// TLS and message acknowledgement. This keeps activity retries from
// overlapping indefinitely with a hung delivery.
func sendSMTP(ctx context.Context, addr, host string, credentials smtp.Auth, from, to string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err = c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if err = c.Auth(credentials); err != nil {
		return err
	}
	if err = c.Mail(from); err != nil {
		return err
	}
	if err = c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	// Data.Close confirms acceptance. A later failure to say QUIT must not
	// cause a duplicate delivery.
	return w.Close()
}

// buildMessage assembles the raw message with sanitised headers.
func (s *SMTPSender) buildMessage(to, subject, body string) []byte {
	from := fmt.Sprintf("%s <%s>", headerSafe(s.fromName), s.from)
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s",
		from, to, mime.QEncoding.Encode("utf-8", headerSafe(subject)), body)
	return []byte(msg)
}

// MagicLinkEmailBody returns an HTML email body for a magic link.
func MagicLinkEmailBody(link string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<body style="font-family: sans-serif; max-width: 600px; margin: 0 auto; padding: 20px;">
  <h2 style="color: #333;">Sign in to iamhero.dev</h2>
  <p>Click the button below to sign in. This link expires in 15 minutes.</p>
  <a href="%s" style="display: inline-block; padding: 12px 24px; background-color: #2563eb; color: white; text-decoration: none; border-radius: 6px; font-weight: bold;">
    Sign In
  </a>
  <p style="color: #666; font-size: 14px; margin-top: 20px;">If you didn't request this, you can safely ignore this email.</p>
</body>
</html>`, link)
}
