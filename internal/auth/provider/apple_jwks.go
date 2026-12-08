package provider

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	appleIssuer  = "https://appleid.apple.com"
	appleKeysURL = "https://appleid.apple.com/auth/keys"
	// appleKeysTTL: Apple rotates keys rarely; a cache avoids a request per
	// sign-in, and an unknown kid forces a refresh anyway.
	appleKeysTTL = time.Hour
)

// appleKeys fetches and caches Apple's public signing keys (JWKS).
type appleKeys struct {
	url    string
	client *http.Client

	mu      sync.Mutex // guards keys and fetched: sign-ins run concurrently
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

func newAppleKeys(url string) *appleKeys {
	return &appleKeys{url: url, client: &http.Client{Timeout: 10 * time.Second}}
}

// key returns the key with the given kid, refreshing the cache when it is
// stale or the kid is unknown (key rotation).
func (k *appleKeys) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key, ok := k.keys[kid]; ok && time.Since(k.fetched) < appleKeysTTL {
		return key, nil
	}
	if err := k.refresh(ctx); err != nil {
		return nil, err
	}
	key, ok := k.keys[kid]
	if !ok {
		return nil, fmt.Errorf("apple signing key %q not found", kid)
	}
	return key, nil
}

func (k *appleKeys) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, http.NoBody)
	if err != nil {
		return fmt.Errorf("apple jwks request: %w", err)
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return fmt.Errorf("apple jwks fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() // read-only body
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("apple jwks: status %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return fmt.Errorf("apple jwks decode: %w", err)
	}
	keys := make(map[string]*rsa.PublicKey, len(set.Keys))
	for _, jk := range set.Keys {
		if jk.Kty != "RSA" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(jk.N)
		e, errE := base64.RawURLEncoding.DecodeString(jk.E)
		if errN != nil || errE != nil {
			continue // skip a malformed key, keep the others
		}
		keys[jk.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	k.keys, k.fetched = keys, time.Now()
	return nil
}

// verifyIDToken checks the signature (against Apple's JWKS), issuer, audience
// (our client id) and expiry of an Apple id_token and returns its claims.
func (a *Apple) verifyIDToken(ctx context.Context, idToken string) (jwt.MapClaims, error) {
	claims := jwt.MapClaims{}
	_, err := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(appleIssuer),
		jwt.WithAudience(a.cfg.ClientID),
		jwt.WithExpirationRequired(),
	).ParseWithClaims(idToken, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return a.keys.key(ctx, kid)
	})
	if err != nil {
		return nil, fmt.Errorf("apple id token: %w", err)
	}
	return claims, nil
}

// claimBool reads a boolean that Apple sends either as a JSON bool or as the
// string "true" (email_verified, is_private_email).
func claimBool(claims jwt.MapClaims, name string) bool {
	switch v := claims[name].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}
