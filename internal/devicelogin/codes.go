// Package devicelogin signs a browser in by approval from a device that is
// already signed in (the OAuth "device flow" idea, with a QR code):
//
//  1. The new browser asks for a request and keeps a secret device code in an
//     httpOnly cookie. It shows a QR code and a short user code.
//  2. The signed-in device opens the QR link, compares the user code and the
//     browser/IP it sees, chooses what to grant (areas, length) and approves.
//  3. The new browser polls with its cookie; only the cookie's device code
//     can collect the approval, and it can do so once.
//
// The secret never leaves the new browser's cookie (Redis keeps only its
// hash), and the QR link carries only an unrelated lookup id, so seeing the
// QR code or the user code is not enough to sign in.
package devicelogin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// UserCodeAlphabet has no I, L, O, 0 or 1, which are easy to misread when
// two people compare a code across two screens.
const UserCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// UserCodeLen is the number of characters in a user code (shown XXXX-XXXX).
const UserCodeLen = 8

// NewDeviceCode returns the secret kept in the new browser's cookie:
// 256 random bits, URL-safe.
func NewDeviceCode() (string, error) {
	return randomString(32, base64.RawURLEncoding.EncodeToString)
}

// NewLookupID returns the handle in the QR link: 128 random bits as hex.
func NewLookupID() (string, error) {
	return randomString(16, hex.EncodeToString)
}

func randomString(n int, enc func([]byte) string) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return enc(buf), nil
}

// NewUserCode returns UserCodeLen characters from UserCodeAlphabet. It draws
// bytes and drops those above the largest multiple of the alphabet size, so
// every character is equally likely (no modulo bias).
func NewUserCode() (string, error) {
	limit := byte(256 - 256%len(UserCodeAlphabet))
	out := make([]byte, 0, UserCodeLen)
	buf := make([]byte, UserCodeLen*2)
	for len(out) < UserCodeLen {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("random bytes: %w", err)
		}
		for _, b := range buf {
			if b < limit && len(out) < UserCodeLen {
				out = append(out, UserCodeAlphabet[int(b)%len(UserCodeAlphabet)])
			}
		}
	}
	return string(out), nil
}

// FormatUserCode shows a code as XXXX-XXXX.
func FormatUserCode(code string) string {
	if len(code) != UserCodeLen {
		return code
	}
	return code[:UserCodeLen/2] + "-" + code[UserCodeLen/2:]
}

// NormalizeUserCode accepts what a person types ("k7q4 md2x", "K7Q4-MD2X")
// and returns the canonical code; ok is false when it is not a valid code.
func NormalizeUserCode(in string) (code string, ok bool) {
	in = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(in)))
	if len(in) != UserCodeLen {
		return "", false
	}
	for _, r := range in {
		if !strings.ContainsRune(UserCodeAlphabet, r) {
			return "", false
		}
	}
	return in, true
}

// ValidLookupID reports whether s looks like a lookup id (32 hex chars). It
// is checked before the value goes into a Redis key, a cookie or a URL.
func ValidLookupID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && s == strings.ToLower(s)
}

// hashCode is how a device code is stored: Redis never holds the secret.
func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
