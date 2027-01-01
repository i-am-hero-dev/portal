package provider

import (
	"fmt"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestMagicLink(t *testing.T) (*MagicLink, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewMagicLink(rdb, "https://iamhero.test"), mr
}

// TestMagicLink_TokenIsSingleUseAndHashed: the token works once, and Redis
// never holds the token itself (a dump must not contain working links).
func TestMagicLink_TokenIsSingleUseAndHashed(t *testing.T) {
	ml, mr := newTestMagicLink(t)
	ctx := t.Context()

	token, err := ml.GenerateToken(ctx, "hero@example.com")
	require.NoError(t, err)

	for _, k := range mr.Keys() {
		assert.NotContains(t, k, token, "Redis key must not contain the raw token")
	}

	email, err := ml.ValidateToken(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, "hero@example.com", email)

	_, err = ml.ValidateToken(ctx, token)
	require.Error(t, err, "second use must fail")
	assert.Empty(t, mr.Keys(), "token key is gone after use")
}

func TestMagicLink_UnknownTokenRefused(t *testing.T) {
	ml, _ := newTestMagicLink(t)
	_, err := ml.ValidateToken(t.Context(), "never-issued")
	require.Error(t, err)
}

// TestMagicLink_Allow: budgets per IP+address (3), per address (5) and per IP (20).
func TestMagicLink_Allow(t *testing.T) {
	ml, mr := newTestMagicLink(t)
	ctx := t.Context()

	for i := 1; i <= 3; i++ {
		ok, err := ml.Allow(ctx, "1.1.1.1", "a@example.com")
		require.NoError(t, err)
		assert.True(t, ok, "request %d", i)
	}
	ok, err := ml.Allow(ctx, "1.1.1.1", "A@example.com ")
	require.NoError(t, err)
	assert.False(t, ok, "pair budget spent (spelling does not matter)")

	for _, k := range mr.Keys() {
		assert.NotContains(t, k, "a@example.com")
		assert.NotContains(t, k, "1.1.1.1")
	}

	// One IP walking many addresses hits the per-IP budget.
	var last bool
	for i := 0; i <= mlLimitIPN; i++ {
		last, err = ml.Allow(ctx, "9.9.9.9", fmt.Sprintf("user%d@example.com", i))
		require.NoError(t, err)
	}
	assert.False(t, last, "address over the per-IP budget")
}
