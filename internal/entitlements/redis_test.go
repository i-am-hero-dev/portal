package entitlements_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/entitlements"
)

func newRedis(t *testing.T) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() }) //nolint:errcheck // test cleanup
	return rdb, mr
}

func TestRedisRateLimiter_WindowAndRetryAfter(t *testing.T) {
	rdb, mr := newRedis(t)
	rl := entitlements.NewRedisRateLimiter(rdb)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		ok, _, err := rl.Allow(ctx, "k", 3, time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
	}
	ok, wait, err := rl.Allow(ctx, "k", 3, time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Greater(t, wait, 50*time.Second)
	assert.LessOrEqual(t, wait, time.Minute)

	mr.FastForward(61 * time.Second)
	ok, _, err = rl.Allow(ctx, "k", 3, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "the counter expired with its window")
}

func TestRedisCounters_IncrDecrGet(t *testing.T) {
	rdb, mr := newRedis(t)
	c := entitlements.NewRedisCounters(rdb)
	ctx := context.Background()

	n, err := c.Get(ctx, "q")
	require.NoError(t, err)
	assert.EqualValues(t, 0, n, "a missing key is 0")

	n, err = c.Incr(ctx, "q", time.Hour)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	n, err = c.Incr(ctx, "q", time.Hour)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	require.NoError(t, c.Decr(ctx, "q"))
	n, err = c.Get(ctx, "q")
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Positive(t, mr.TTL("q"), "the counter always has an expiry")
}

func TestRedisRateLimiter_Refund(t *testing.T) {
	rdb, mr := newRedis(t)
	rl := entitlements.NewRedisRateLimiter(rdb)
	ctx := context.Background()

	ok, _, err := rl.Allow(ctx, "k", 1, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, rl.Refund(ctx, "k"))
	ok, _, err = rl.Allow(ctx, "k", 1, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "the refunded count is free again")

	// A refund after the window ended must not leave a key without expiry
	// at -1 (a free extra request for ever).
	mr.FastForward(61 * time.Second)
	require.NoError(t, rl.Refund(ctx, "k"))
	assert.False(t, mr.Exists("ent:rl:k"))
	require.NoError(t, rl.Refund(ctx, "never"))
	assert.False(t, mr.Exists("ent:rl:never"))
}
