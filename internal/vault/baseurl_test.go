package vault

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckBaseURL(t *testing.T) {
	for _, bad := range []string{
		"http://f.example.com", "https://user:pw@f.example.com", "https://10.0.0.1", "https://[::1]",
		"https://localhost", "https://nas.local", "https://f.example.com/?x=1", "https://f.example.com/#a", "https://intranet", "https://x.internal",
	} {
		_, err := checkBaseURL(bad)
		assert.Error(t, err, bad)
	}
	got, err := checkBaseURL("https://files.example.com:8443/proxy/")
	require.NoError(t, err)
	assert.Equal(t, "https://files.example.com:8443/proxy", got)
}
