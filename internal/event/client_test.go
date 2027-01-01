package event

import (
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// Closing a publisher or subscriber must leave the shared client open for its
// owner to close once: a second Close on a closed client is the error the
// waiter and the hub logged on every deploy.
func TestWatermill_CloseLeavesTheSharedClientToItsOwner(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})

	pub, err := NewWatermillPublisher(rdb, zap.NewNop())
	require.NoError(t, err)
	sub, err := NewWatermillSubscriber(rdb, "group", zap.NewNop())
	require.NoError(t, err)

	require.NoError(t, pub.Close())
	require.NoError(t, sub.Close())
	require.NoError(t, rdb.Close(), "the owner's close is the first and only one")
}
