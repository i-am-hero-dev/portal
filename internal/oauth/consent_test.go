package oauth

import (
	"bytes"
	"context"
	"strings"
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

// Both faces of the page have a heading and a landmark; the explanation is a
// note under the card, not a row in it.
func TestConsentPage_Structure(t *testing.T) {
	for name, d := range map[string]ConsentData{
		"ask":   {Client: "Claude", Redirect: "http://localhost:5312", Local: true, Areas: []string{"Work"}},
		"error": {Error: "Unknown client or redirect address."},
	} {
		t.Run(name, func(t *testing.T) {
			html := renderConsent(t, d)
			assert.Contains(t, html, "<main")
			assert.Contains(t, html, `<h1 id="consent-h">`)
			_, under, _ := strings.Cut(html, "</section>")
			assert.Equal(t, d.Error == "", strings.Contains(under, "Limited to one area"))
			assert.Equal(t, d.Error != "", strings.Contains(html, `class="t-form-error" role="alert"`))
		})
	}
}
