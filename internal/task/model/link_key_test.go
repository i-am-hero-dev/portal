package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Links that open the same page must get the same key; links that open
// different pages must not.
func TestLinkKey_Table(t *testing.T) {
	obs := "obsidian://open?file=meetings%2F2026-11-26&vault=Notes"
	cases := []struct {
		name, a, b string
		same       bool
	}{
		{"scheme and host case", "HTTPS://GitHub.com/a/b", "https://github.com/a/b", true},
		{"path stays case-sensitive", "https://github.com/A/b", "https://github.com/a/b", false},
		{"trailing slash", "https://github.com/a/b/", "https://github.com/a/b", true},
		{"root slash", "https://example.com/", "https://example.com", true},
		{"fragment dropped", "https://example.com/doc#section-2", "https://example.com/doc", true},
		{"utm params dropped", "https://example.com/doc?utm_source=x&UTM_medium=y", "https://example.com/doc", true},
		{"other params kept", "https://example.com/doc?id=1", "https://example.com/doc?id=2", false},
		{"param order", "https://example.com/d?a=1&b=2", "https://example.com/d?b=2&a=1", true},
		{"utm dropped but real param kept", "https://example.com/d?id=7&utm_campaign=z", "https://example.com/d?id=7", true},
		{"default port", "https://example.com:443/x", "https://example.com/x", true},
		{"other port differs", "https://example.com:8443/x", "https://example.com/x", false},
		{"http differs from https", "http://example.com/x", "https://example.com/x", false},
		{"obsidian param order", obs, "obsidian://open?vault=Notes&file=meetings%2F2026-11-26", true},
		{"obsidian .md suffix and case", obs, "obsidian://open?vault=notes&file=Meetings%2F2026-11-26.md", true},
		{"obsidian ignores other params", obs, obs + "&line=40", true},
		{"obsidian other file", obs, "obsidian://open?vault=Notes&file=meetings%2F2026-11-27", false},
		{"obsidian other vault", obs, "obsidian://open?vault=work&file=meetings%2F2026-11-26", false},
		{"obsidian fragment", obs + "#12:40", obs, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ka, kb := LinkKey(c.a), LinkKey(c.b)
			assert.NotEmpty(t, ka)
			assert.NotEmpty(t, kb)
			assert.Equal(t, c.same, ka == kb, "%q vs %q", ka, kb)
			assert.Equal(t, ka, LinkKey(ka), "idempotent: a key can be passed back in")
		})
	}
}

func TestLinkKey_InvalidIsEmpty(t *testing.T) {
	for _, raw := range []string{"", "javascript:alert(1)", "/relative", "https://", "ftp://x.y/z"} {
		assert.Empty(t, LinkKey(raw), raw)
	}
}

func TestValidateLinkKey(t *testing.T) {
	assert.NoError(t, ValidateLinkKey(LinkKey("https://example.com/a")))
	assert.Error(t, ValidateLinkKey(""))
	assert.Error(t, ValidateLinkKey("javascript:alert(1)"))
	assert.Error(t, ValidateLinkKey("https://example.com/"+strings.Repeat("a", MaxLinkKeyLen)), "too long")
}

// NormalizeLinks stamps the key on write.
func TestNormalizeLinks_SetsKey(t *testing.T) {
	out, err := NormalizeLinks([]Link{{URL: "https://Example.com/a/?utm_source=x", Key: "forged"}})
	assert.NoError(t, err)
	assert.Equal(t, "https://example.com/a", out[0].Key, "a caller-supplied key is overwritten")
}
