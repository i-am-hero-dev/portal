package api

import (
	"testing"

	"github.com/stretchr/testify/assert"

	authmw "iamhero.dev/internal/auth/middleware"
)

// TestOAuthStateSameSite: only Apple (cross-site form POST) needs None, and
// only when Secure is on, since browsers drop SameSite=None without Secure.
func TestOAuthStateSameSite(t *testing.T) {
	t.Cleanup(func() { authmw.SetSecureCookies(true) })
	cases := []struct {
		provider string
		secure   bool
		want     string
	}{
		{"apple", true, "None"},
		{"apple", false, "Lax"},
		{"github", true, "Lax"},
		{"google", true, "Lax"},
	}
	for _, tc := range cases {
		authmw.SetSecureCookies(tc.secure)
		assert.Equal(t, tc.want, oauthStateSameSite(tc.provider), tc.provider)
	}
}
