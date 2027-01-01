package fiberzap

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/redisstat"
)

type fixedPause time.Duration

func (p fixedPause) During(_, _ time.Time) (late, cpu time.Duration) { return time.Duration(p), 0 }

// A slow request says what it waited for: Redis, or the whole process.
func TestNew_SlowRequestSaysWhereTheTimeWent(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	app := fiber.New()
	app.Use(New(zap.New(core), fixedPause(40*time.Millisecond)))
	call := redisstat.Hook{}.ProcessHook(func(context.Context, redis.Cmder) error {
		time.Sleep(SlowRequest + 10*time.Millisecond)
		return nil
	})
	app.Get("/slow", func(c fiber.Ctx) error {
		return call(c.Context(), redis.NewIntCmd(c.Context(), "incr", "ratelimit:secret"))
	})
	app.Get("/failed", func(c fiber.Ctx) error {
		_ = call(c.Context(), nil)
		return c.SendStatus(503)
	})
	quick := redisstat.Hook{}.ProcessHook(func(context.Context, redis.Cmder) error { return nil })
	app.Get("/fast", func(c fiber.Ctx) error {
		return quick(c.Context(), redis.NewIntCmd(c.Context(), "incr", "k"))
	})
	for _, p := range []string{"/slow", "/fast", "/failed"} {
		_, err := app.Test(httptest.NewRequest("GET", p, nil), dockertool.RequestLimit)
		require.NoError(t, err)
	}

	slow, fast := logs.All()[0], logs.All()[1]
	assert.Equal(t, "slow request", slow.Message)
	assert.EqualValues(t, 1, slow.ContextMap()["redis_ops"])
	assert.GreaterOrEqual(t, slow.ContextMap()["redis"], SlowRequest)
	assert.Equal(t, "incr", slow.ContextMap()["redis_slowest"], "the command, not its key")
	assert.GreaterOrEqual(t, slow.ContextMap()["redis_slowest_time"], SlowRequest)
	assert.Equal(t, false, slow.ContextMap()["redis_slowest_new_conn"])
	assert.NotContains(t, fast.ContextMap(), "redis_slowest")
	assert.Equal(t, 40*time.Millisecond, slow.ContextMap()["sched_late"])
	assert.Equal(t, 40*time.Millisecond, logs.All()[2].ContextMap()["sched_late"], "a slow failure says it too")
	assert.EqualValues(t, 1, fast.ContextMap()["redis_ops"])
	assert.NotContains(t, fast.ContextMap(), "sched_late")
	assert.NotContains(t, fast.ContextMap(), "rpc_method")
}
