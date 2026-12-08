package entitlements

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"iamhero.dev/pkg/utc"
)

// RateLimiter counts requests per key in a fixed window and says how long a
// refused caller must wait. A fixed window allows up to 2x the limit across a
// window edge; that is fine for abuse protection and costs one Redis round
// trip with no per-request state.
type RateLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (ok bool, retryAfter time.Duration, err error)
}

// RedisRateLimiter is the production limiter.
type RedisRateLimiter struct{ rdb *redis.Client }

// NewRedisRateLimiter creates the limiter on rdb.
func NewRedisRateLimiter(rdb *redis.Client) *RedisRateLimiter { return &RedisRateLimiter{rdb: rdb} }

var _ RateLimiter = (*RedisRateLimiter)(nil)

// Allow implements RateLimiter. INCR, EXPIRE NX and PTTL run in one
// transaction: the counter never exists without its expiry, and the wait
// reported to a refused caller is the time left in the window.
func (l *RedisRateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	k := "ent:rl:" + key
	pipe := l.rdb.TxPipeline()
	incr := pipe.Incr(ctx, k)
	pipe.ExpireNX(ctx, k, window)
	ttl := pipe.PTTL(ctx, k)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, 0, fmt.Errorf("rate limit: %w", err)
	}
	if incr.Val() <= int64(limit) {
		return true, 0, nil
	}
	wait := ttl.Val()
	if wait <= 0 {
		wait = window
	}
	return false, wait, nil
}

// MemoryRateLimiter is the same fixed window in process, for tests.
type MemoryRateLimiter struct {
	mu  sync.Mutex
	now func() time.Time
	w   map[string]*memWindow
}

type memWindow struct {
	n     int
	reset time.Time
}

// NewMemoryRateLimiter creates a limiter; now nil = utc.Now.
func NewMemoryRateLimiter(now func() time.Time) *MemoryRateLimiter {
	if now == nil {
		now = utc.Now
	}
	return &MemoryRateLimiter{now: now, w: map[string]*memWindow{}}
}

var _ RateLimiter = (*MemoryRateLimiter)(nil)

// Allow implements RateLimiter.
func (l *MemoryRateLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.w[key]
	if w == nil || !now.Before(w.reset) {
		w = &memWindow{reset: now.Add(window)}
		l.w[key] = w
	}
	w.n++
	if w.n <= limit {
		return true, 0, nil
	}
	return false, w.reset.Sub(now), nil
}
