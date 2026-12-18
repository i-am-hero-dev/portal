// Package vaultlink is the one format of a vault file link (HERO-117), shared
// by the hub, which signs links, and files-proxy, which checks them. Keeping
// both sides on this package means the format cannot drift.
//
// A token is base64url(JSON claims) "." base64url(Ed25519 signature over the
// claims bytes). It is deliberately not JWT: no algorithm field to confuse,
// one key type, about 60 lines to review.
package vaultlink

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TTL is how long a link is valid. A viewing session (files-proxy) then
// covers the many Range requests of a video player.
const TTL = 10 * time.Minute

// Claims is what a link says. Aud is the vault id: a proxy serves only its
// own vault, so a link for another user's vault is refused there.
type Claims struct {
	Aud  string `json:"aud"`  // vault id the link is for
	Kid  string `json:"kid"`  // id of the hub key that signed it (rotation)
	Path string `json:"path"` // vault-relative file path, checked by CleanPath
	Exp  int64  `json:"exp"`  // unix seconds
	JTI  string `json:"jti"`  // unique id: a proxy accepts each link once
	Task string `json:"task"` // task key the link was minted for (audit)
	User string `json:"user"` // who asked for it (audit)
}

// Verification errors; files-proxy maps them to HTTP statuses.
var (
	ErrMalformed  = errors.New("vaultlink: malformed token")
	ErrUnknownKey = errors.New("vaultlink: unknown key id")
	ErrSignature  = errors.New("vaultlink: bad signature")
	ErrAudience   = errors.New("vaultlink: token is for another vault")
	ErrExpired    = errors.New("vaultlink: token expired")
)

var b64 = base64.RawURLEncoding

// Sign returns the token for c, signed with key. c.Kid must name key.
func Sign(c Claims, key ed25519.PrivateKey) (string, error) {
	if c.Kid == "" || c.Aud == "" || c.JTI == "" || c.Exp == 0 {
		return "", fmt.Errorf("vaultlink: kid, aud, jti and exp are required")
	}
	if _, err := CleanPath(c.Path); err != nil {
		return "", err
	}
	body, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("vaultlink: encode claims: %w", err)
	}
	return b64.EncodeToString(body) + "." + b64.EncodeToString(ed25519.Sign(key, body)), nil
}

// Verify checks the signature with the key named by kid, then that the token
// is for vault aud and not expired at now. The path is checked again: a
// proxy must not trust the hub's check alone.
func Verify(token string, keys map[string]ed25519.PublicKey, aud string, now time.Time) (Claims, error) {
	var c Claims
	bodyPart, sigPart, ok := strings.Cut(token, ".")
	if !ok {
		return c, ErrMalformed
	}
	body, err1 := b64.DecodeString(bodyPart)
	sig, err2 := b64.DecodeString(sigPart)
	if err1 != nil || err2 != nil || len(sig) != ed25519.SignatureSize {
		return c, ErrMalformed
	}
	if err := json.Unmarshal(body, &c); err != nil {
		return Claims{}, ErrMalformed
	}
	key, ok := keys[c.Kid]
	if !ok || len(key) != ed25519.PublicKeySize {
		return Claims{}, ErrUnknownKey
	}
	if !ed25519.Verify(key, body, sig) {
		return Claims{}, ErrSignature
	}
	if c.Aud != aud {
		return Claims{}, ErrAudience
	}
	if now.Unix() >= c.Exp {
		return Claims{}, ErrExpired
	}
	if _, err := CleanPath(c.Path); err != nil {
		return Claims{}, err
	}
	return c, nil
}
