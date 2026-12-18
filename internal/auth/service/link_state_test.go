package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth"
	"iamhero.dev/pkg/areascope"
)

// TestLinkState: a state works once, only for the user and provider it was
// issued to; missing, wrong and reused states are refused (HERO-325).
func TestLinkState(t *testing.T) {
	mr := miniredis.RunT(t)
	s := &Service{rdb: redis.NewClient(&redis.Options{Addr: mr.Addr()})}
	ctx := context.Background()

	st, err := s.NewLinkState(ctx, "u1", "github")
	require.NoError(t, err)
	require.ErrorIs(t, s.ConsumeLinkState(ctx, "u1", "github", ""), auth.ErrInvalidToken, "missing")
	require.ErrorIs(t, s.ConsumeLinkState(ctx, "u1", "github", "nope"), auth.ErrInvalidToken, "wrong")
	require.NoError(t, s.ConsumeLinkState(ctx, "u1", "github", st), "normal flow")
	require.ErrorIs(t, s.ConsumeLinkState(ctx, "u1", "github", st), auth.ErrInvalidToken, "reused")

	st, err = s.NewLinkState(ctx, "u1", "github")
	require.NoError(t, err)
	require.ErrorIs(t, s.ConsumeLinkState(ctx, "u2", "github", st), auth.ErrInvalidToken, "another user")
	st, err = s.NewLinkState(ctx, "u1", "github")
	require.NoError(t, err)
	require.ErrorIs(t, s.ConsumeLinkState(ctx, "u1", "google", st), auth.ErrInvalidToken, "another provider")

	scoped := areascope.With(ctx, &areascope.Scope{Areas: []string{"home"}})
	_, err = s.NewLinkState(scoped, "u1", "github")
	require.Error(t, err, "area-limited sessions get no state")
}
