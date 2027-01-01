package apps

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/live"
)

// Listeners waiting for events never take a connection from the requests,
// and there is one for each topic whatever the number of cores.
func TestOpenRedis_ListenersHaveTheirOwnConnections(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb, streams, err := openRedis(fiber.New(), "redis://"+mr.Addr(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = rdb.Close(), streams.Close() })
	assert.Greater(t, streams.Options().PoolSize, 2*len(live.Topics))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := range streams.Options().PoolSize {
		go streams.XRead(ctx, &redis.XReadArgs{Streams: []string{fmt.Sprintf("topic-%d", i), "0"}, Block: 0})
	}
	require.Eventually(t, func() bool { return streams.PoolStats().TotalConns >= 50 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, rdb.Set(ctx, "session", "x", time.Minute).Err())
	assert.Zero(t, rdb.PoolStats().Timeouts)
	assert.LessOrEqual(t, rdb.PoolStats().TotalConns, uint32(2))
}

func TestOpenRedis_NoRedisNoHub(t *testing.T) {
	_, _, err := openRedis(fiber.New(), "redis://127.0.0.1:1", zap.NewNop())
	assert.ErrorContains(t, err, "reach redis")
}
