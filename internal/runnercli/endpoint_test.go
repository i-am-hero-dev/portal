package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckEndpointBase_RefusesInjection(t *testing.T) {
	for _, bad := range []string{`https://a.example.com" -A x`, "https://a.example.com x", `https://a.example.com\x`, "https://a.example.com/\n", "https://u:p@a.example.com", "https://a.example.com/?q=1", "ftp://a.example.com"} {
		require.Error(t, CheckEndpointBase(bad), bad)
	}
	require.NoError(t, CheckEndpointBase("https://gateway.example.com/v1"))
	require.NoError(t, CheckEndpointBase("http://localhost:8080"))
}
