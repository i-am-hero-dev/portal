package oauth

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func renderConsent(t *testing.T, d ConsentData) string { //nolint:gocritic // test helper, a copy is fine
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, ConsentPage(d).Render(context.Background(), &buf))
	return buf.String()
}

// A non-loopback redirect shows the full host:port and a warning; a loopback
// one does not warn.
func TestConsentPage_WarnsOnRemoteRedirect(t *testing.T) {
	remote := renderConsent(t, ConsentData{Client: "Claude", Redirect: originOf("https://evil.example.com:8443/cb"), Local: false})
	assert.Contains(t, remote, "https://evil.example.com:8443")
	assert.Contains(t, remote, "NOT ON THIS COMPUTER")

	local := renderConsent(t, ConsentData{Client: "Claude", Redirect: originOf("http://localhost:5312/cb"), Local: true})
	assert.NotContains(t, local, "NOT ON THIS COMPUTER")
}
