// Package signature is the one implementation of the "sha256=<hex>" HMAC
// body signature used by GitHub (X-Hub-Signature-256), our outbound
// webhooks (X-Iamhero-Signature) and inbound hooks.
package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// Sign returns "sha256=" + hex(HMAC-SHA256(secret, body)).
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	_, _ = m.Write(body) // hash.Hash.Write never returns an error
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Valid checks header against the body in constant time. An empty secret
// never validates, so a missing config cannot accept unsigned requests.
func Valid(secret, body []byte, header string) bool {
	if len(secret) == 0 || header == "" {
		return false
	}
	return hmac.Equal([]byte(Sign(secret, body)), []byte(header))
}
