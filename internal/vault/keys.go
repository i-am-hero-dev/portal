package vault

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
)

// Keyring holds the hub's Ed25519 signing keys. Only the hub has the private
// halves; proxies get the public ones in the heartbeat response, so a
// compromised proxy cannot mint links. The first key signs; the others are
// kept so links signed before a rotation still verify until they expire.
type Keyring struct {
	active string
	priv   map[string]ed25519.PrivateKey
	order  []string
}

// ParseKeyring reads "kid:base64seed[,kid:base64seed…]" (VAULT_SIGNING_KEYS);
// each seed is 32 bytes (ed25519.SeedSize), std base64. Empty → nil, nil:
// the feature is off.
func ParseKeyring(spec string) (*Keyring, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	k := &Keyring{priv: map[string]ed25519.PrivateKey{}}
	for _, part := range strings.Split(spec, ",") {
		kid, b64seed, ok := strings.Cut(strings.TrimSpace(part), ":")
		seed, err := base64.StdEncoding.DecodeString(b64seed)
		if !ok || kid == "" || err != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("vault signing keys: entry %d is not kid:base64(32-byte seed)", len(k.order)+1)
		}
		if _, dup := k.priv[kid]; dup {
			return nil, fmt.Errorf("vault signing keys: kid %q twice", kid)
		}
		k.priv[kid] = ed25519.NewKeyFromSeed(seed)
		k.order = append(k.order, kid)
	}
	k.active = k.order[0]
	return k, nil
}

// Active returns the kid and key that sign new links.
func (k *Keyring) Active() (string, ed25519.PrivateKey) { return k.active, k.priv[k.active] }

// Public returns every public key, base64 by kid, for the heartbeat reply.
func (k *Keyring) Public() map[string]string {
	out := make(map[string]string, len(k.priv))
	for kid, p := range k.priv {
		out[kid] = base64.StdEncoding.EncodeToString(p.Public().(ed25519.PublicKey))
	}
	return out
}
