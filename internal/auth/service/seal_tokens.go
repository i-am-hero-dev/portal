package service

import (
	"fmt"

	"iamhero.dev/internal/auth"
)

// Purposes the provider tokens are sealed for (pkg/crypto Keyring, HERO-268).
// The record is "<provider>/<external id>", known before the user document
// exists, so a token copied to another account or field does not open.
const (
	PurposeOAuthAccess  = "oauth.access"
	PurposeOAuthRefresh = "oauth.refresh"
)

// TokenRecord is the record a provider's tokens are sealed for.
func TokenRecord(provider, externalID string) string { return provider + "/" + externalID }

// sealTokens seals the access and refresh token of one provider link.
func (s *Service) sealTokens(provider, externalID string, tp *auth.ProviderTokenPair) (access, refresh string, err error) {
	rec := TokenRecord(provider, externalID)
	if access, err = s.keys.Seal(tp.AccessToken, PurposeOAuthAccess, rec); err != nil {
		return "", "", fmt.Errorf("encrypt access token: %w", err)
	}
	if refresh, err = s.keys.Seal(tp.RefreshToken, PurposeOAuthRefresh, rec); err != nil {
		return "", "", fmt.Errorf("encrypt refresh token: %w", err)
	}
	return access, refresh, nil
}
