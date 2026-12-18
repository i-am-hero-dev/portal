// Package email provides email address validation and sanitization.
// Centralizes email handling to prevent header injection and ensure consistent
// validation across the application (auth, notifications, etc.).
package email

import (
	"fmt"
	"net/mail"
	"strings"
)

// Validate checks that addr is a well-formed email address.
// Uses net/mail.ParseAddress (RFC 5322) and rejects addresses that contain
// characters dangerous for SMTP header injection (\r, \n).
func Validate(addr string) error {
	if addr == "" {
		return fmt.Errorf("email address is empty")
	}

	// Reject CRLF injection attempts before any parsing.
	if strings.ContainsAny(addr, "\r\n") {
		return fmt.Errorf("email address contains invalid characters")
	}

	parsed, err := mail.ParseAddress(addr)
	if err != nil {
		return fmt.Errorf("invalid email address %q: %w", addr, err)
	}

	// net/mail accepts "Display Name <addr>" — ensure we got a bare address
	// or at least that the Address part is sane.
	if parsed.Address == "" {
		return fmt.Errorf("email address is empty after parsing")
	}

	// Must contain exactly one @.
	parts := strings.Split(parsed.Address, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("invalid email address %q: missing local or domain part", addr)
	}

	// Domain must contain at least one dot (no bare hostnames).
	if !strings.Contains(parts[1], ".") {
		return fmt.Errorf("invalid email domain in %q", addr)
	}

	return nil
}

// Normalize lowercases and trims whitespace from an email address.
func Normalize(addr string) string {
	return strings.ToLower(strings.TrimSpace(addr))
}
