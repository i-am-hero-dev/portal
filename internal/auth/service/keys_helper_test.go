package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/crypto"
)

// testKeys is the keyring the service tests seal provider tokens with.
func testKeys(t *testing.T) *crypto.Keyring {
	t.Helper()
	k, err := crypto.NewKeyring("k1", []byte("01234567890123456789012345678901"), nil)
	require.NoError(t, err)
	return k
}
