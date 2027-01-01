package service

import (
	"context"
	"errors"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/logctx"
)

// refreshPrefix marks refresh tokens; they are never accepted as bearer
// tokens (Authenticate wants tokenPrefix and looks up hash, not refreshHash).
const refreshPrefix = "ihrr_"

// CreateOAuth stores a token that expires after apitoken.AccessTTL and can
// be renewed with the refresh token it returns (HERO-266).
func (s *Service) CreateOAuth(ctx context.Context, in *apitoken.CreateInput, clientID string) (*apitoken.OAuthGrant, error) {
	t, plain, err := s.build(ctx, in)
	if err != nil {
		return nil, err
	}
	refresh, err := newPlain(refreshPrefix)
	if err != nil {
		return nil, err
	}
	accessExp := t.CreatedAt.Add(apitoken.AccessTTL)
	refreshExp := t.CreatedAt.Add(apitoken.RefreshTTL)
	t.AccessExpiresAt, t.ExpiresAt = &accessExp, &refreshExp
	t.RefreshHash, t.OAuthClientID = hashToken(refresh), clientID
	if err := s.storage.Create(ctx, t); err != nil {
		return nil, err
	}
	s.noteChange(t.TenantID)
	logctx.L(ctx, s.log).Info("oauth api token created", zap.String("tokenID", t.ID.Hex()))
	return &apitoken.OAuthGrant{Access: plain, Refresh: refresh, AccessExpires: accessExp}, nil
}

// Refresh rotates the token holding refreshPlain: new access and refresh
// values, fresh expiries, same record (its name, areas and history stay).
// The old refresh value is single use: a second try finds nothing.
func (s *Service) Refresh(ctx context.Context, refreshPlain, clientID string) (*apitoken.OAuthGrant, error) {
	if !strings.HasPrefix(refreshPlain, refreshPrefix) || clientID == "" {
		return nil, apitoken.ErrInvalidRefresh
	}
	access, err := newPlain(tokenPrefix)
	if err != nil {
		return nil, err
	}
	refresh, err := newPlain(refreshPrefix)
	if err != nil {
		return nil, err
	}
	now := s.timeFn()
	r := &apitoken.Rotation{
		OldRefreshHash: hashToken(refreshPlain), ClientID: clientID,
		Hash: hashToken(access), RefreshHash: hashToken(refresh), Prefix: access[:len(tokenPrefix)+6],
		AccessExpires: now.Add(apitoken.AccessTTL), RefreshExpires: now.Add(apitoken.RefreshTTL), Now: now,
	}
	if err := s.storage.Rotate(ctx, r); err != nil {
		if errors.Is(err, apitoken.ErrTokenNotFound) {
			return nil, apitoken.ErrInvalidRefresh
		}
		return nil, err
	}
	return &apitoken.OAuthGrant{Access: access, Refresh: refresh, AccessExpires: r.AccessExpires}, nil
}
