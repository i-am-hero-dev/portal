// Package provider implements OAuth and authentication provider abstractions.
package provider

import (
	"context"

	"iamhero.dev/internal/auth"
)

// Provider is an alias for the auth.Provider interface.
type Provider = auth.Provider

// UserInfo is an alias for auth.ProviderUserInfo.
type UserInfo = auth.ProviderUserInfo

// TokenPair is an alias for auth.ProviderTokenPair.
type TokenPair = auth.ProviderTokenPair

// Exchanger defines the OAuth code exchange capability.
type Exchanger interface {
	Name() string
	AuthURL(state string) string
	Exchange(ctx context.Context, code string) (*UserInfo, *TokenPair, error)
}
