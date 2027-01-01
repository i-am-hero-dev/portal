package service

import (
	"crypto/rand"
	"encoding/hex"

	"iamhero.dev/internal/auth"
)

func generateRandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// normalizeEmail and emailHash are short names for the shared helpers in
// package auth (the SMTP and event code outside this package log hashes too).
func normalizeEmail(email string) string { return auth.NormalizeEmail(email) }

func emailHash(email string) string { return auth.EmailHash(email) }
