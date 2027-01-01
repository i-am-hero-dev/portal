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

	mu      sync.Mutex // guards the fields below: sign-ins run concurrently
	keys    map[string]*rsa.PublicKey
	fetched time.Time
	started int // number of the latest fetch that began
	stored  int // number of the fetch that keys came from
}

func newAppleKeys(url string) *appleKeys {
	return &appleKeys{url: url, client: &http.Client{Timeout: 10 * time.Second}}
}

// key returns the key with the given kid, refreshing the cache when it is
// stale or the kid is unknown (key rotation). The lock is not held while the
// keys are fetched: a sign-in must not wait past its own deadline for another.
// Fetches can therefore end out of order, and one that began earlier never
// replaces the keys of one that began later.
func (k *appleKeys) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	key, fetchNo := k.cached(kid)
	if key != nil {
		return key, nil
	}
	keys, err := k.fetch(ctx)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if fetchNo > k.stored {
		k.keys, k.fetched, k.stored = keys, time.Now(), fetchNo
	}
	key, ok := k.keys[kid]
	if !ok {
		return nil, fmt.Errorf("apple signing key %q not found", kid)
	}
	return key, nil
}

// cached returns the key, or nil and the number of the fetch the caller must
// now make.
func (k *appleKeys) cached(kid string) (key *rsa.PublicKey, fetchNo int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key = k.keys[kid]; key != nil && time.Since(k.fetched) < appleKeysTTL {
		return key, 0
	}
	k.started++
	return nil, k.started
}

func (k *appleKeys) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("apple jwks request: %w", err)
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("apple jwks fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() // read-only body
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("apple jwks: status %d", resp.StatusCode)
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
		return nil, fmt.Errorf("apple jwks decode: %w", err)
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
	return keys, nil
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
