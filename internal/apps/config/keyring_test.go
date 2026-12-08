package config

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncryptConfig_Keyring(t *testing.T) {
	cur := "01234567890123456789012345678901"
	old := base64.StdEncoding.EncodeToString([]byte("abcdefghijabcdefghijabcdefghij01"))

	k, err := EncryptConfig{Key: cur, KeyID: "k2", OldKeys: "k1:" + old}.Keyring()
	require.NoError(t, err)
	assert.Equal(t, "k2", k.CurrentID())

	for name, c := range map[string]EncryptConfig{
		"short key":     {Key: "short", KeyID: "k1"},
		"no colon":      {Key: cur, KeyID: "k2", OldKeys: "k1"},
		"not base64":    {Key: cur, KeyID: "k2", OldKeys: "k1:!!"},
		"old same id":   {Key: cur, KeyID: "k1", OldKeys: "k1:" + old},
	} {
		_, err := c.Keyring()
		assert.Error(t, err, name)
	}
}
