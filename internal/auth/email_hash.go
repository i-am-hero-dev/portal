package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// NormalizeEmail makes an address comparable: "Hero@Example.com " and
// "hero@example.com" are the same mailbox, and without this they would be two
// accounts (or a way around an "already exists" check).
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// EmailHash is how an address appears in logs and rate-limit keys: enough to
// correlate the lines of one sign-in, not enough to read the mailbox (an
// address is personal data and must not sit in logs).
func EmailHash(email string) string {
	sum := sha256.Sum256([]byte(NormalizeEmail(email)))
	return hex.EncodeToString(sum[:6])
}
