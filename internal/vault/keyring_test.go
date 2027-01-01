package vault_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/vault"
)

func TestParseKeyring(t *testing.T) {
	k, err := vault.ParseKeyring("")
	require.NoError(t, err)
	assert.Nil(t, k)
	for _, bad := range []string{"k1", "k1:notb64!", "k1:AAAA", ":AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", testKeys + ",k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="} {
		_, err := vault.ParseKeyring(bad)
		require.Error(t, err, bad)
	}
}
