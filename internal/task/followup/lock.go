package followup

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

const (
	// lease is how long a lock outlives a process that died with it.
	lease = 30 * time.Second
	// workFor bounds the work under a lock well below the lease, so a slow holder
	// has stopped before another one can start.
	workFor = 10 * time.Second
	waitFor = 5 * time.Second
	pollGap = 25 * time.Millisecond
)

// unlock deletes the lock only when it is still the caller's.
var unlock = redis.NewScript(`if redis.call("GET", KEYS[1]) == ARGV[1] then return redis.call("DEL", KEYS[1]) end return 0`)

// RedisLock is a Lock that all processes of the app share.
type RedisLock struct {
	rdb redis.UniversalClient
	log *zap.Logger
	// prefix of the keys, and what a caller that waited too long is told.
	prefix, busy string
}

// NewRedisLock creates the lock.
func NewRedisLock(rdb redis.UniversalClient, log *zap.Logger) *RedisLock {
	return NewNamedLock(rdb, log, "followup:lock:", "another review of this task is storing its follow_ups: post the verdict again. Nothing was stored")
}

// NewNamedLock is the lock for another purpose: its keys start with prefix, and busy says
// what a caller that waited too long can do.
func NewNamedLock(rdb redis.UniversalClient, log *zap.Logger, prefix, busy string) *RedisLock {
	return &RedisLock{rdb: rdb, log: log, prefix: prefix, busy: busy}
}

// Do runs work while no other caller runs one with the same key. It waits for the
// other one for a short time, then returns a conflict without running work.
func (l *RedisLock) Do(ctx context.Context, key string, work func(context.Context) error) error {
	key, mine := l.prefix+key, uuid.NewString()
	for wait := time.After(waitFor); ; {
		got, err := l.rdb.SetNX(ctx, key, mine, lease).Result() //nolint:staticcheck // atomic claim of the lock
		if err != nil {
			return fmt.Errorf("take the lock %s: %w", key, err)
		}
		if got {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
			return errx.Conflict(l.busy)
		case <-time.After(pollGap):
		}
	}
	defer func() {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := unlock.Run(end, l.rdb, []string{key}, mine).Err(); err != nil { // the work is done; the lock ends with its lease
			logctx.L(ctx, l.log).Warn("a lock was not released", zap.String("key", key), zap.Duration("lease", lease), zap.Error(err))
		}
	}()
	bounded, cancel := context.WithTimeout(ctx, workFor)
	defer cancel()
	return work(bounded)
}
