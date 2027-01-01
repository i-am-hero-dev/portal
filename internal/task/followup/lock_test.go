package followup

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/task/model"
)

func redisLock(t *testing.T) (*RedisLock, *miniredis.Miniredis) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { assert.NoError(t, rdb.Close()) })
	return NewRedisLock(rdb, zap.NewNop()), mr
}

func TestRedisLock_OneAtATime(t *testing.T) {
	l, mr := redisLock(t)
	var inside, most atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			assert.NoError(t, l.Do(context.Background(), "a", func(ctx context.Context) error {
				until, bounded := ctx.Deadline()
				assert.True(t, bounded && time.Until(until) < lease, "it stops before the lock ends")
				most.Store(max(most.Load(), inside.Add(1)))
				time.Sleep(2 * time.Millisecond)
				inside.Add(-1)
				return nil
			}))
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, most.Load())
	assert.Empty(t, mr.Keys(), "all are released")
}

func TestRedisLock_HeldOrDown(t *testing.T) {
	l, mr := redisLock(t)
	never := func(context.Context) error { return errors.New("it ran without the lock") }
	require.NoError(t, l.Do(context.Background(), "a", func(ctx context.Context) error {
		short, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, l.Do(short, "a", never), context.DeadlineExceeded)
		return l.Do(ctx, "b", func(context.Context) error { return nil })
	}))
	require.NoError(t, l.Do(context.Background(), "a", func(context.Context) error {
		return mr.Set("followup:lock:a", "of another one") // the lease ended meanwhile
	}))
	assert.True(t, mr.Exists("followup:lock:a"), "the lock of another one stays")
	mr.Close()
	require.ErrorContains(t, l.Do(context.Background(), "c", never), "take the lock followup:lock:")
}

func TestFile_FirstFindingsAtOnce(t *testing.T) {
	l, _ := redisLock(t)
	m, src := &mem{}, reviewed()
	var wg sync.WaitGroup
	for _, p := range []model.ReviewPoint{typo, noTest, typo, noTest} {
		wg.Go(func() { // each with a service of its own, as in two hubs
			_, err := New(m, m, l, "https://hub.test").File(context.Background(), src, "a1b2c3d4", []model.ReviewPoint{p})
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	require.Len(t, m.tasks, 1)
	assert.Contains(t, m.tasks[0].Description, "a typo")
	assert.Contains(t, m.tasks[0].Description, "no test")
}

// What the work did stands when only the release fails, and the log says so.
func TestRedisLock_AFailedReleaseIsLogged(t *testing.T) {
	l, mr := redisLock(t)
	core, logs := observer.New(zap.WarnLevel)
	l.log = zap.New(core)
	require.NoError(t, l.Do(context.Background(), "a", func(context.Context) error {
		mr.SetError("READONLY")
		return nil
	}))
	require.Equal(t, 1, logs.Len())
	said := logs.All()[0].ContextMap()
	assert.Equal(t, "followup:lock:a", said["key"])
	assert.Contains(t, said["error"], "READONLY")

	mr.SetError("")
	mr.FastForward(lease)
	require.NoError(t, l.Do(context.Background(), "a", func(context.Context) error { return nil }), "it ended with its lease")
	assert.Equal(t, 1, logs.Len())
}
