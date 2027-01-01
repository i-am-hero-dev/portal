package event_test

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/event/model"
)

func TestPublish_AStreamHasACap(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	pub, err := event.NewWatermillPublisher(rdb, zap.NewNop())
	require.NoError(t, err)
	ctx := context.Background()
	for range 2100 {
		require.NoError(t, pub.Publish(ctx, &model.Event{EventID: "e", EventType: "task.updated"}))
	}
	kept, err := rdb.XLen(ctx, "task.updated").Result()
	require.NoError(t, err)
	require.EqualValues(t, 2000, kept)
}
