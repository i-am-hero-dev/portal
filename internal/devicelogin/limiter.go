package devicelogin

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limiter counts events per key in Redis: a fixed window that starts at
// the first event. Simple on purpose; it is a brake on guessing, not billing.
type Limiter struct {
	rdb *redis.Client
}

// NewLimiter creates a limiter on rdb.
func NewLimiter(rdb *redis.Client) *Limiter { return &Limiter{rdb: rdb} }

// Allow records one event for key and reports whether it is within limit
// events per window. An unreachable Redis fails closed (returns an error).
func (l *Limiter) Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error) {
	k := "devlogin:rl:" + key
	// One transaction: the counter can never exist without its expiry (NX =
	// only set it on the first event), so a crash cannot block a key forever.
	pipe := l.rdb.TxPipeline()
	incr := pipe.Incr(ctx, k)
	pipe.ExpireNX(ctx, k, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("rate limit: %w", err)
	}
	n := incr.Val()
	return n <= limit, nil
}
