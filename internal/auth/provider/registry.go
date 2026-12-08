package provider

import (
	"fmt"
	"os"

	"github.com/redis/go-redis/v9"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
)

// Registry holds initialized auth providers.
type Registry struct {
	providers map[string]auth.Provider
	magicLink *MagicLink
}

// NewRegistry creates a provider registry from config.
// OAuth callback URLs follow the pattern: {APP_BASE_URL}/auth/{provider}/callback
//   - GitHub: {APP_BASE_URL}/auth/github/callback
//   - Google: {APP_BASE_URL}/auth/google/callback
//   - Apple:  {APP_BASE_URL}/auth/apple/callback
func NewRegistry(cfg *config.Config, rdb *redis.Client) (*Registry, error) {
	r := &Registry{
		providers: make(map[string]auth.Provider),
	}

	baseURL := cfg.App.BaseURL

	if cfg.GitHub.IsConfigured() {
		r.providers["github"] = NewGitHub(
			cfg.GitHub.ClientID,
			cfg.GitHub.ClientSecret,
			baseURL+"/auth/github/callback",
		)
	}

	if cfg.Google.IsConfigured() {
		r.providers["google"] = NewGoogle(
			cfg.Google.ClientID,
			cfg.Google.ClientSecret,
			baseURL+"/auth/google/callback",
		)
	}

	if cfg.Apple.IsConfigured() {
		keyData, err := os.ReadFile(cfg.Apple.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("read apple private key %s: %w", cfg.Apple.PrivateKeyPath, err)
		}
		r.providers["apple"] = NewApple(
			cfg.Apple.ClientID,
			cfg.Apple.TeamID,
			cfg.Apple.KeyID,
			keyData,
			baseURL+"/auth/apple/callback",
		)
	}

	ml := NewMagicLink(rdb, baseURL)
	r.magicLink = ml
	r.providers["email"] = ml

	return r, nil
}

// Get returns a provider by name.
func (r *Registry) Get(name string) (auth.Provider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// MagicLink returns the magic link provider.
func (r *Registry) MagicLink() *MagicLink {
	return r.magicLink
}

// NewMockRegistry creates a registry with a single provider for testing.
func NewMockRegistry(name string, p auth.Provider) *Registry {
	return &Registry{
		providers: map[string]auth.Provider{name: p},
	}
}

// SetMagicLink sets the magic link provider, useful for testing.
func (r *Registry) SetMagicLink(ml *MagicLink) {
	r.magicLink = ml
}

// Available returns the names of all registered providers.
func (r *Registry) Available() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	return names
}

// AvailableOAuthProviders returns only OAuth provider names (excludes "email").
func (r *Registry) AvailableOAuthProviders() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		if name != "email" {
			names = append(names, name)
		}
	}
	return names
}

// HasProvider returns true if the named provider is registered.
func (r *Registry) HasProvider(name string) bool {
	_, ok := r.providers[name]
	return ok
}
