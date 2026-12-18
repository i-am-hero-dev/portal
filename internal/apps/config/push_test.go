package config

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPushConfig_Validate(t *testing.T) {
	pub := base64.RawURLEncoding.EncodeToString(make([]byte, 65))
	priv := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	cases := []struct {
		name    string
		c       PushConfig
		wantErr bool
		enabled bool
	}{
		{"all empty = off", PushConfig{}, false, false},
		{"all set", PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "mailto:me@example.com"}, false, true},
		{"https subject", PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "https://iamhero.dev"}, false, true},
		{"missing private", PushConfig{PublicKey: pub, Subject: "mailto:me@example.com"}, true, false},
		{"missing subject", PushConfig{PublicKey: pub, PrivateKey: priv}, true, false},
		{"placeholder public key", PushConfig{PublicKey: "CHANGE_ME", PrivateKey: priv, Subject: "mailto:me@example.com"}, true, false},
		{"placeholder private key", PushConfig{PublicKey: pub, PrivateKey: "CHANGE_ME", Subject: "mailto:me@example.com"}, true, false},
		{"bad subject", PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "me@example.com"}, true, false},
	}
	for _, c := range cases {
		err := c.c.validate()
		if c.wantErr {
			require.Error(t, err, c.name)
		} else {
			require.NoError(t, err, c.name)
			require.Equal(t, c.enabled, c.c.Enabled(), c.name)
		}
	}
}
