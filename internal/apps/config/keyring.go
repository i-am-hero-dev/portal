package config

import (
	"encoding/base64"
	"fmt"
	"strings"

	"iamhero.dev/pkg/crypto"
)

// Keyring builds the keyring for stored secrets from ENCRYPTION_KEY,
// ENCRYPTION_KEY_ID and ENCRYPTION_KEYS_OLD (HERO-268).
//
// Rotation: put the current key into ENCRYPTION_KEYS_OLD under its id, set a
// new ENCRYPTION_KEY with a new ENCRYPTION_KEY_ID, deploy (the hub then seals
// with the new key and still opens the old values), and add a migration that
// calls the same rewrite as migration 028 so the old key can be dropped.
// The deploy takes both from the vault and refuses to lose the key in use (ansible/VAULT-TEMPLATE.md).
// The waiter does that by itself at its start for the keys of the security scans.
func (c EncryptConfig) Keyring() (*crypto.Keyring, error) {
	old := map[string][]byte{}
	for _, part := range strings.Split(c.OldKeys, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, b64, ok := strings.Cut(part, ":")
		if !ok {
			return nil, fmt.Errorf("ENCRYPTION_KEYS_OLD: %q is not id:base64key", id)
		}
		key, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("ENCRYPTION_KEYS_OLD: key %q is not base64", id)
		}
		old[id] = key
	}
	k, err := crypto.NewKeyring(c.KeyID, []byte(c.Key), old)
	if err != nil {
		return nil, fmt.Errorf("ENCRYPTION_KEY: %w", err)
	}
	return k, nil
}
