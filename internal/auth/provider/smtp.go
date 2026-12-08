// Package provider contains auth provider implementations including SMTP email sending.
package provider

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"strconv"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/pkg/email"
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

// Send sends an email via SMTP.
// Validates the recipient address to prevent SMTP header injection.
func (s *SMTPSender) Send(_ context.Context, to, subject, body string) error {
	if err := email.Validate(to); err != nil {
		return fmt.Errorf("invalid recipient: %w", err)
	}

	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	smtpAuth := smtp.PlainAuth("", s.username, s.password, s.host)

	from := fmt.Sprintf("%s <%s>", s.fromName, s.from)
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s",
		from, to, subject, body)

	if err := smtp.SendMail(addr, smtpAuth, s.from, []string{to}, []byte(msg)); err != nil {
		return fmt.Errorf("send email %s: %w", auth.EmailHash(to), err)
	}
	return nil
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
