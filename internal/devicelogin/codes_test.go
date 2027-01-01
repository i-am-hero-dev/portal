package devicelogin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewUserCode_LengthAndAlphabet(t *testing.T) {
	seen := map[string]bool{}
	for range 500 {
		code, err := NewUserCode()
		require.NoError(t, err)
		require.Len(t, code, UserCodeLen)
		for _, r := range code {
			require.True(t, strings.ContainsRune(UserCodeAlphabet, r), "char %q outside the alphabet", r)
		}
		seen[code] = true
	}
	require.Greater(t, len(seen), 495, "codes are random, not repeating")
}

func TestUserCodeAlphabet_NoAmbiguousCharacters(t *testing.T) {
	for _, bad := range "ILO01" {
		require.NotContains(t, UserCodeAlphabet, string(bad))
	}
}

func TestNewDeviceCode_AtLeast128Bits(t *testing.T) {
	a, err := NewDeviceCode()
	require.NoError(t, err)
	b, err := NewDeviceCode()
	require.NoError(t, err)
	require.NotEqual(t, a, b)
	require.GreaterOrEqual(t, len(a), 22, "base64 of >= 16 bytes")
}

func TestNewLookupID_Valid(t *testing.T) {
	id, err := NewLookupID()
	require.NoError(t, err)
	require.True(t, ValidLookupID(id))
	require.False(t, ValidLookupID("zz"+id[2:]))
	require.False(t, ValidLookupID(strings.ToUpper(id)))
	require.False(t, ValidLookupID(""))
}

func TestNormalizeUserCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"K7Q4-MD2X", "K7Q4MD2X", true},
		{" k7q4 md2x ", "K7Q4MD2X", true},
		{"K7Q4MD2", "", false},    // too short
		{"K7Q4-MD2O", "", false},  // O is not in the alphabet
		{"K7Q4-MD2XX", "", false}, // too long
		{"", "", false},
		// What a phone keyboard produces: lower case, a space or no dash,
		// stray spaces around and inside, a tab.
		{"k7q4-md2x", "K7Q4MD2X", true},
		{"K7Q4MD2X", "K7Q4MD2X", true},
		{"K7Q4  MD2X", "K7Q4MD2X", true},
		{"\tK7Q4 - MD2X\n", "K7Q4MD2X", true}, // pasted with surrounding whitespace
		{"K7Q4_MD2X", "", false},
	}
	for _, tc := range cases {
		got, ok := NormalizeUserCode(tc.in)
		require.Equal(t, tc.ok, ok, tc.in)
		require.Equal(t, tc.want, got, tc.in)
	}
	require.Equal(t, "K7Q4-MD2X", FormatUserCode("K7Q4MD2X"))
}
