package config

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// PushConfig enables Web Push (HERO-235). The VAPID key pair identifies this
// server to the browser vendors' push services; Subject is a contact for them.
// All three empty = push is off (the profile panel says so, nothing is sent).
// Generate a pair with: go run ./cmd/pushkeys
type PushConfig struct {
	PublicKey  string `env:"PUSH_VAPID_PUBLIC_KEY"`
	PrivateKey string `env:"PUSH_VAPID_PRIVATE_KEY"`
	Subject    string `env:"PUSH_SUBJECT"`
}

// Enabled reports whether push is configured.
func (c PushConfig) Enabled() bool {
	return c.PublicKey != "" && c.PrivateKey != "" && c.Subject != ""
}

// validate rejects a half-set or malformed configuration: a typo in one value
// would otherwise only show up as failed pushes later. The check runs in every
// environment, so an invalid placeholder copied from .env.example fails fast.
func (c PushConfig) validate() error {
	if c.PublicKey == "" && c.PrivateKey == "" && c.Subject == "" {
		return nil
	}
	if !c.Enabled() {
		return fmt.Errorf("PUSH_VAPID_PUBLIC_KEY, PUSH_VAPID_PRIVATE_KEY and PUSH_SUBJECT must be set together (or all left empty)")
	}
	if !keyBytes(c.PublicKey, 65) {
		return fmt.Errorf("PUSH_VAPID_PUBLIC_KEY must be a base64url P-256 public key (65 bytes)")
	}
	if !keyBytes(c.PrivateKey, 32) {
		return fmt.Errorf("PUSH_VAPID_PRIVATE_KEY must be a base64url P-256 private key (32 bytes)")
	}
	if !strings.HasPrefix(c.Subject, "mailto:") && !strings.HasPrefix(c.Subject, "https://") {
		return fmt.Errorf("PUSH_SUBJECT must start with mailto: or https://")
	}
	return nil
}

// keyBytes reports whether s is base64url (padding optional) of exactly n bytes.
func keyBytes(s string, n int) bool {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	return err == nil && len(b) == n
}
