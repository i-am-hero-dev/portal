package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAuthProvider_JSONHidesTokens: GET/PUT /auth/profile serialise *User, so
// the sealed OAuth tokens must not appear (HERO-354).
func TestAuthProvider_JSONHidesTokens(t *testing.T) {
	u := &User{AuthProviders: []AuthProvider{{Type: "google", AccessToken: "v1:k:AAA", RefreshToken: "v1:k:BBB"}}}
	b, err := json.Marshal(u)
	require.NoError(t, err)
	require.NotContains(t, string(b), "v1:k:")
	require.NotContains(t, string(b), "accessToken")
}

// TestUser_WithoutProviderTokens: the audit copy has no tokens and the
// original stays intact.
func TestUser_WithoutProviderTokens(t *testing.T) {
	u := &User{AuthProviders: []AuthProvider{{Type: "google", AccessToken: "a", RefreshToken: "r"}}}
	c := u.WithoutProviderTokens()
	require.Empty(t, c.AuthProviders[0].AccessToken)
	require.Empty(t, c.AuthProviders[0].RefreshToken)
	require.Equal(t, "a", u.AuthProviders[0].AccessToken)
	require.Nil(t, (*User)(nil).WithoutProviderTokens())
}
