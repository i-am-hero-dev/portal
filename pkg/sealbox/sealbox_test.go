package sealbox_test

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/sealbox"
)

func TestSeal_Open_RoundTrip(t *testing.T) {
	pub, priv, err := sealbox.GenerateKey()
	require.NoError(t, err)
	blob, err := sealbox.Seal(pub, []byte("sk_test_123"))
	require.NoError(t, err)
	require.NotContains(t, string(blob), "sk_test_123")
	plain, err := sealbox.Open(pub, priv, blob)
	require.NoError(t, err)
	require.Equal(t, "sk_test_123", string(plain))
}

func TestOpen_AnotherRunnersKeyCannotOpen(t *testing.T) {
	pubA, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	pubB, privB, err := sealbox.GenerateKey()
	require.NoError(t, err)
	blob, err := sealbox.Seal(pubA, []byte("secret"))
	require.NoError(t, err)
	_, err = sealbox.Open(pubB, privB, blob)
	require.ErrorIs(t, err, sealbox.ErrCannotOpen)
}

func TestSeal_SameValueTwice_DiffersEachTime(t *testing.T) {
	pub, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	a, err := sealbox.Seal(pub, []byte("v"))
	require.NoError(t, err)
	b, err := sealbox.Seal(pub, []byte("v"))
	require.NoError(t, err)
	require.NotEqual(t, a, b)
}

func TestKey_EncodeDecode(t *testing.T) {
	pub, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	got, err := sealbox.DecodeKey(sealbox.EncodeKey(pub))
	require.NoError(t, err)
	require.Equal(t, pub, got)
	require.Equal(t, sealbox.Fingerprint(pub), sealbox.Fingerprint(got))
	for _, bad := range []string{"", "not base64!", "AAAA"} {
		_, err = sealbox.DecodeKey(bad)
		require.Error(t, err, bad)
	}
}

// HERO-364: low-order public keys are refused, a real one still parses.
func TestDecodeKey_RejectsLowOrderPoints(t *testing.T) {
	zero := make([]byte, sealbox.KeySize)
	one := make([]byte, sealbox.KeySize)
	one[0] = 1
	for name, b := range map[string][]byte{"zero": zero, "one": one} {
		_, err := sealbox.DecodeKey(base64.StdEncoding.EncodeToString(b))
		require.Error(t, err, name)
	}
	pub, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	_, err = sealbox.DecodeKey(sealbox.EncodeKey(pub))
	require.NoError(t, err)
}
