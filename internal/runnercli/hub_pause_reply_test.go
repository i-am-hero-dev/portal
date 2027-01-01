package runnercli

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// A report that its caller gives five seconds is sent after a short pause all the same.
func TestHubPause_AShortBeatPauseIsWaitedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		c.pause.until[bucketBeat] = utc.Now().Add(time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := c.Readopt(ctx, bson.NewObjectID().Hex(), 1)
		require.NoError(t, err)
		assert.Equal(t, []time.Duration{time.Second}, hub.taken("report"))
	})
}

// The wait for a limit is not taken from the time of the call that comes after it.
func TestHubPause_ASlowReplyAfterAPause(t *testing.T) {
	t.Run("a rule of an approval", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, hub := timedClient(t)
			hub.slow["approval rules"] = 2500 * time.Millisecond
			c.pause.until[bucketAPI] = utc.Now().Add(1800 * time.Millisecond)
			door := &judgeDoor{hub: c, run: &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 1}, session: "session"}
			_, err := door.exchange(proto.WithLeaseEpoch(t.Context(), 1), &proto.ApprovalExchange{Op: proto.ApprovalRules})
			require.NoError(t, err)
			assert.Len(t, hub.all(), 1)
		})
	})
	t.Run("the close of a lost session", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, hub := timedClient(t)
			hub.slow["commands close"] = 3 * time.Second
			c.pause.until[bucketAPI] = utc.Now().Add(2800 * time.Millisecond)
			closed := false
			c.closeLostCommands(t.Context(), bson.NewObjectID().Hex(), "session", 1, time.Minute, zap.NewNop(), func() { closed = true })
			c.later.Wait()
			assert.True(t, closed)
			assert.Equal(t, []time.Duration{2800 * time.Millisecond}, hub.taken("commands close"))
		})
	})
}
