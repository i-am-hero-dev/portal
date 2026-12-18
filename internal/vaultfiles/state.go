package vaultfiles

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// State is what files-proxy keeps between restarts. The session key is
// generated here and never leaves the machine: only this proxy can make or
// check its viewing sessions.
type State struct {
	HubURL     string            `json:"hub_url"`
	VaultID    string            `json:"vault_id"`
	Name       string            `json:"name"`
	Token      string            `json:"token"`       // source token: heartbeat + usage only
	SessionKey string            `json:"session_key"` // base64, HMAC key for /v/ sessions
	Keys       map[string]string `json:"keys"`        // last known hub public keys, base64 by kid
}

// LoadState reads the state file; a missing file says to enroll first.
func LoadState(path string) (*State, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is the operator's own config
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no state at %s: run files-proxy enroll <code> first", path)
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("decode state %s: %w", path, err)
	}
	if s.VaultID == "" || s.Token == "" || s.SessionKey == "" {
		return nil, fmt.Errorf("state %s is incomplete: enroll again", path)
	}
	return &s, nil
}

// Save writes the state atomically with mode 0600 (it holds the token).
func (s *State) Save(path string) error {
	if s.SessionKey == "" {
		s.SessionKey = base64.StdEncoding.EncodeToString([]byte(rand.Text() + rand.Text()))
	}
	raw, err := json.MarshalIndent(s, "", "  ") //nolint:gosec // the state file is where the secrets belong (mode 0600)
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("state dir: %w", err)
	}
	// Synced before the rename: after a power cut the state is either the
	// old file or the new one, never an empty file (which would mean
	// "enroll again").
	tmp := path + ".tmp"
	if err := writeSynced(tmp, raw); err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace state: %w", err)
	}
	return nil
}

// keyset is the hub public keys in use, replaced by each heartbeat reply.
type keyset struct {
	mu   sync.RWMutex
	keys map[string]ed25519.PublicKey
}

// set replaces the keys; entries that are not valid keys are skipped.
func (k *keyset) set(in map[string]string) {
	m := make(map[string]ed25519.PublicKey, len(in))
	for kid, b := range in {
		if raw, err := base64.StdEncoding.DecodeString(b); err == nil && len(raw) == ed25519.PublicKeySize {
			m[kid] = raw
		}
	}
	k.mu.Lock()
	k.keys = m
	k.mu.Unlock()
}

func (k *keyset) get() map[string]ed25519.PublicKey {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys
}

func writeSynced(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // the operator's own state path
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close() //nolint:errcheck // the write error is the one to report
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close() //nolint:errcheck // the sync error is the one to report
		return err
	}
	return f.Close()
}
