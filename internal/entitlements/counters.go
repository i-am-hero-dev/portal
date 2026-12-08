package entitlements

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisCounters keeps the counters in Redis so every hub instance and the
// waiter share them.
type RedisCounters struct{ rdb *redis.Client }

// NewRedisCounters creates the store on rdb.
func NewRedisCounters(rdb *redis.Client) *RedisCounters { return &RedisCounters{rdb: rdb} }

var _ Counters = (*RedisCounters)(nil)

// Incr implements Counters. Increment and expiry go in one transaction (NX:
// only on the first event) so a crash cannot leave a counter without expiry.
func (c *RedisCounters) Incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	pipe := c.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, fmt.Errorf("incr %s: %w", key, err)
	}
	return incr.Val(), nil
}

// Decr implements Counters.
func (c *RedisCounters) Decr(ctx context.Context, key string) error {
	if err := c.rdb.Decr(ctx, key).Err(); err != nil {
		return fmt.Errorf("decr %s: %w", key, err)
	}
	return nil
}

// Get implements Counters.
func (c *RedisCounters) Get(ctx context.Context, key string) (int64, error) {
	v, err := c.rdb.Get(ctx, key).Result()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get %s: %w", key, err)
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse counter %s: %w", key, err)
	}
	return n, nil
}

// MemoryCounters is an in-process store for tests and single-process tools.
// It ignores TTLs: a test controls the key (the day) itself.
type MemoryCounters struct {
	mu sync.Mutex
	m  map[string]int64
}

// NewMemoryCounters creates an empty store.
func NewMemoryCounters() *MemoryCounters { return &MemoryCounters{m: map[string]int64{}} }

var _ Counters = (*MemoryCounters)(nil)

// Incr implements Counters.
func (c *MemoryCounters) Incr(_ context.Context, key string, _ time.Duration) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key]++
	return c.m[key], nil
}

// Decr implements Counters.
func (c *MemoryCounters) Decr(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key]--
	return nil
}

// Get implements Counters.
func (c *MemoryCounters) Get(_ context.Context, key string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key], nil
}
