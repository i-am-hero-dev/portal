// Package sealbox seals a value for one runner (HERO-166 run secrets).
//
// Each runner holds an X25519 key pair; the hub knows only the public half.
// A value is sealed with NaCl box's anonymous mode (an ephemeral sender key,
// so the hub keeps no key that could open anything): only the holder of the
// runner's private key can open it, and a blob sealed for one runner is
// noise to every other.
package sealbox

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
)

// KeySize is the length of a public or private key in bytes.
const KeySize = 32

// ErrCannotOpen: the blob is damaged or was sealed for another key.
var ErrCannotOpen = errors.New("sealed value cannot be opened with this key")

// GenerateKey makes a key pair.
func GenerateKey() (pub, priv *[KeySize]byte, err error) {
	pub, priv, err = box.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate key: %w", err)
	}
	return pub, priv, nil
}

// Seal encrypts plain for the holder of pub.
func Seal(pub *[KeySize]byte, plain []byte) ([]byte, error) {
	out, err := box.SealAnonymous(nil, plain, pub, rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}
	return out, nil
}

// Open decrypts a blob sealed for pub with the matching priv.
func Open(pub, priv *[KeySize]byte, sealed []byte) ([]byte, error) {
	plain, ok := box.OpenAnonymous(nil, sealed, pub, priv)
	if !ok {
		return nil, ErrCannotOpen
	}
	return plain, nil
}

// EncodeKey is the text form of a key (standard base64), as the runner
// reports its public key to the hub.
func EncodeKey(k *[KeySize]byte) string { return base64.StdEncoding.EncodeToString(k[:]) }

// DecodeKey parses EncodeKey's output; anything but exactly 32 bytes is
// refused, so a hub never seals for a malformed key.
func DecodeKey(s string) (*[KeySize]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != KeySize {
		return nil, errors.New("a key is 32 bytes in base64")
	}
	var k [KeySize]byte
	copy(k[:], b)
	// Low-order Curve25519 points (all zeros, 1, ...) make every shared
	// secret a constant, so sealing for one protects nothing (HERO-364).
	// X25519 reports them by returning an all-zero result as an error.
	probe := [KeySize]byte{9}
	if _, err := curve25519.X25519(probe[:], k[:]); err != nil {
		return nil, errors.New("a key must not be a low-order point")
	}
	return &k, nil
}

// Fingerprint names a public key in 16 hex characters. A sealed blob keeps
// the fingerprint it was sealed for, so a runner whose key changed (a new
// key file) is told apart from one that never had the secret.
func Fingerprint(pub *[KeySize]byte) string {
	sum := sha256.Sum256(pub[:])
	return hex.EncodeToString(sum[:8])
}

// PublicOf derives the public key of a private one, so a runner keeps a
// single private-key file.
func PublicOf(priv *[KeySize]byte) (*[KeySize]byte, error) {
	b, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return nil, fmt.Errorf("derive public key: %w", err)
	}
	var pub [KeySize]byte
	copy(pub[:], b)
	return &pub, nil
}
