// Package service — user_create.go finds or creates users on sign-in.
package service

import (
	"context"
	"errors"

	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

func (s *Service) findOrCreateUser(ctx context.Context, providerName string, userInfo *auth.ProviderUserInfo, tokenPair *auth.ProviderTokenPair) (*model.User, error) {
	userInfo.Email = normalizeEmail(userInfo.Email)

	// Try to find by provider first
	user, err := s.storage.FindByProvider(ctx, providerName, userInfo.ExternalID)
	if err == nil {
		return user, nil
	}

	var domainErr *errx.Error
	if !errors.As(err, &domainErr) || domainErr.Kind() != errx.KindNotFound {
		return nil, err
	}

	// An address the provider did not verify proves nothing: anyone can put
	// "victim@example.com" on a provider account. Linking by it would hand the
	// victim's account over, and even creating a user with it would squat the
	// address (magic link for it would then sign in the squatter). Refuse.
	if userInfo.Email != "" && !userInfo.EmailVerified {
		logctx.L(ctx, s.log).Warn("oauth sign-in refused: email not verified by provider",
			zap.String("provider", providerName), zap.String("emailHash", emailHash(userInfo.Email)))
		return nil, auth.ErrEmailNotVerified
	}

	// Try to find by email (account linking, verified addresses only)
	if userInfo.Email != "" {
		user, err = s.storage.FindByEmail(ctx, userInfo.Email)
		if err == nil {
			// Link this provider to existing user
			if linkErr := s.addProviderToUser(ctx, user.IDHex(), providerName, userInfo, tokenPair); linkErr != nil {
				return nil, linkErr
			}
			return user, nil
		}
		if !errors.As(err, &domainErr) || domainErr.Kind() != errx.KindNotFound {
			return nil, err
		}
	}

	// Create new user
	return s.createNewUser(ctx, providerName, userInfo, tokenPair)
}

// FindOrCreateByEmail looks up a user by email, creating one if not found.
// Exposed for use by dev-login and other internal callers that need user
// resolution without triggering OAuth or magic-link flows.
func (s *Service) FindOrCreateByEmail(ctx context.Context, email string) (*model.User, error) {
	return s.findOrCreateUserByEmail(ctx, email)
}

func (s *Service) findOrCreateUserByEmail(ctx context.Context, email string) (*model.User, error) {
	email = normalizeEmail(email)
	user, err := s.storage.FindByEmail(ctx, email)
	if err == nil {
		return user, nil
	}

	var domainErr *errx.Error
	if !errors.As(err, &domainErr) || domainErr.Kind() != errx.KindNotFound {
		return nil, err
	}

	now := s.timeFn()
	user = &model.User{
		Email:     email,
		Tier:      "free",
		Signup:    signupOf(ctx, "email"),
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := s.storage.Create(ctx, user); err != nil {
		return nil, err
	}
	user.TenantID = user.IDHex()
	if err := s.storage.SetTenantID(ctx, user.ID, user.TenantID); err != nil {
		return nil, err
	}
	s.provisionTenant(ctx, user)
	s.announceSignup(ctx, user)

	return user, nil
}

func (s *Service) createNewUser(ctx context.Context, providerName string, userInfo *auth.ProviderUserInfo, tokenPair *auth.ProviderTokenPair) (*model.User, error) {
	encAccess, encRefresh, err := s.sealTokens(providerName, userInfo.ExternalID, tokenPair)
	if err != nil {
		return nil, err
	}

	now := s.timeFn()
	user := &model.User{
		Email:       userInfo.Email,
		DisplayName: userInfo.DisplayName,
		AvatarURL:   userInfo.AvatarURL,
		Tier:        "free",
		Signup:      signupOf(ctx, providerName),
		AuthProviders: []model.AuthProvider{
			{
				Type:         providerName,
				ExternalID:   userInfo.ExternalID,
				AccessToken:  encAccess,
				RefreshToken: encRefresh,
				TokenExpiry:  tokenPair.Expiry,
				LinkedAt:     now,
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := s.storage.Create(ctx, user); err != nil {
		return nil, err
	}

	// Set tenantID = userID for MVP
	user.TenantID = user.IDHex()
	if err := s.storage.SetTenantID(ctx, user.ID, user.TenantID); err != nil {
		return nil, err
	}
	s.provisionTenant(ctx, user)
	s.announceSignup(ctx, user)

	return user, nil
}

func (s *Service) addProviderToUser(ctx context.Context, userID, providerName string, userInfo *auth.ProviderUserInfo, tokenPair *auth.ProviderTokenPair) error {
	encAccess, encRefresh, err := s.sealTokens(providerName, userInfo.ExternalID, tokenPair)
	if err != nil {
		return err
	}

	ap := model.AuthProvider{
		Type:         providerName,
		ExternalID:   userInfo.ExternalID,
		AccessToken:  encAccess,
		RefreshToken: encRefresh,
		TokenExpiry:  tokenPair.Expiry,
		LinkedAt:     s.timeFn(),
	}

	return s.storage.AddProvider(ctx, userID, ap)
}
