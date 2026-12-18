package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
)

// RevokeStale revokes the current user's tokens nobody used for
// apitoken.StaleAfter: the one-click clean-up on the tokens page (HERO-266).
func (s *Service) RevokeStale(ctx context.Context) (int, error) {
	now := s.timeFn()
	n, err := s.storage.RevokeStale(ctx, now.Add(-apitoken.StaleAfter), now)
	if err != nil {
		return 0, err
	}
	s.log.Info("stale api tokens revoked", zap.Int("count", n))
	return n, nil
}
