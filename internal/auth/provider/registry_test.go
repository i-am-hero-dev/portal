package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/auth"
)

type stubProvider struct{ name string }

func (s *stubProvider) Name() string            { return s.name }
func (s *stubProvider) AuthURL(_ string) string { return "" }
func (s *stubProvider) Exchange(_ context.Context, _ string) (*auth.ProviderUserInfo, *auth.ProviderTokenPair, error) {
	return nil, nil, nil
}

func TestRegistry_AvailableOAuthProviders(t *testing.T) {
	r := &Registry{providers: map[string]auth.Provider{
		"github": &stubProvider{name: "github"},
		"google": &stubProvider{name: "google"},
		"email":  &stubProvider{name: "email"},
	}}

	oauth := r.AvailableOAuthProviders()
	assert.Len(t, oauth, 2)
	assert.NotContains(t, oauth, "email")
}

func TestRegistry_AvailableOAuthProviders_Empty(t *testing.T) {
	r := &Registry{providers: map[string]auth.Provider{
		"email": &stubProvider{name: "email"},
	}}

	oauth := r.AvailableOAuthProviders()
	assert.Empty(t, oauth)
}

func TestRegistry_HasProvider(t *testing.T) {
	r := &Registry{providers: map[string]auth.Provider{
		"github": &stubProvider{name: "github"},
	}}

	assert.True(t, r.HasProvider("github"))
	assert.False(t, r.HasProvider("google"))
}
