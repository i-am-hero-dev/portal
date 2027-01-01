package crypto

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	keyA = []byte("01234567890123456789012345678901")
	keyB = []byte("abcdefghijabcdefghijabcdefghij01")
)

func TestKeyring_SealOpen_BoundToPurposeAndRecord(t *testing.T) {
	k, err := NewKeyring("k1", keyA, nil)
	require.NoError(t, err)

	sealed, err := k.Seal("whsec_x", "inbound.secret", "hook1")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(sealed, "v1:k1:"))

	got, err := k.Open(sealed, "inbound.secret", "hook1")
	require.NoError(t, err)
	assert.Equal(t, "whsec_x", got)

	// Copied into another field or another record: refused.
	_, err = k.Open(sealed, "webhook.secret", "hook1")
	require.Error(t, err)
	_, err = k.Open(sealed, "inbound.secret", "hook2")
	require.Error(t, err)
}

func TestKeyring_Rotation_OldKeyStillOpensAndRewrites(t *testing.T) {
	old, err := NewKeyring("k1", keyA, nil)
	require.NoError(t, err)
	sealed, err := old.Seal("secret", "p", "r")
	require.NoError(t, err)

	k, err := NewKeyring("k2", keyB, map[string][]byte{"k1": keyA})
	require.NoError(t, err)
	got, err := k.Open(sealed, "p", "r")
	require.NoError(t, err)
	assert.Equal(t, "secret", got)

	assert.True(t, k.NeedsRewrite(sealed))
	re, err := k.Rewrite(sealed, "p", "r")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(re, "v1:k2:"))
	assert.False(t, k.NeedsRewrite(re))

	// Without the old key the old value no longer opens.
	only, err := NewKeyring("k2", keyB, nil)
	require.NoError(t, err)
	_, err = only.Open(sealed, "p", "r")
	require.ErrorContains(t, err, "unknown key id")
}

func TestKeyring_Legacy_OnlyThroughRewrite(t *testing.T) {
	legacy, err := Encrypt("token", keyA)
	require.NoError(t, err)
	k, err := NewKeyring("k1", keyA, nil)
	require.NoError(t, err)

	_, err = k.Open(legacy, "p", "r")
	require.ErrorIs(t, err, ErrLegacyFormat, "a value without key id is not accepted in normal use")

	re, err := k.Rewrite(legacy, "p", "r")
	require.NoError(t, err)
	got, err := k.Open(re, "p", "r")
	require.NoError(t, err)
	assert.Equal(t, "token", got)

	same, err := k.Rewrite(re, "p", "r")
	require.NoError(t, err)
	assert.Equal(t, re, same, "already current: unchanged")
	assert.False(t, k.NeedsRewrite(""), "empty stays empty")
}

func TestNewKeyring_Refuses(t *testing.T) {
	for name, f := range map[string]func() error{
		"short key":   func() error { _, err := NewKeyring("k1", []byte("short"), nil); return err },
		"bad id":      func() error { _, err := NewKeyring("K:1", keyA, nil); return err },
		"old same id": func() error { _, err := NewKeyring("k1", keyA, map[string][]byte{"k1": keyB}); return err },
		"old bad key": func() error { _, err := NewKeyring("k1", keyA, map[string][]byte{"k0": []byte("x")}); return err },
	} {
		assert.Error(t, f(), name)
	}
}

func TestKeyring_Open_Malformed(t *testing.T) {
	k, err := NewKeyring("k1", keyA, nil)
	require.NoError(t, err)
	for _, v := range []string{"v1:", "v1:k1", "v1:k1:!!!", "v1:k1:aGVs"} {
		_, err := k.Open(v, "p", "r")
		assert.Error(t, err, v)
	}
}

func TestKeyring_Nil_FailsWithoutPanic(t *testing.T) {
	var k *Keyring
	_, err := k.Seal("x", "p", "r")
	require.ErrorIs(t, err, ErrNoKeyring)
	_, err = k.Open("v1:k1:x", "p", "r")
	require.ErrorIs(t, err, ErrNoKeyring)
}

// HERO-364: a nil keyring (no valid ENCRYPTION_KEY) errors like Seal/Open, it does not panic.
func TestKeyring_Nil_DoesNotPanic(t *testing.T) {
	var k *Keyring
	assert.Equal(t, "", k.CurrentID())
	assert.False(t, k.NeedsRewrite("x"))
	_, err := k.OpenLegacy("x")
	assert.ErrorIs(t, err, ErrNoKeyring)
	_, err = k.Rewrite("x", "p", "r")
	assert.ErrorIs(t, err, ErrNoKeyring)
}
