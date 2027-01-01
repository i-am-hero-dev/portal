package runnercli

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// At a restart a lost session's close that the hub refuses holds nobody up: hello and the
// live sessions go on, and the hub hears of the loss only after the close.
func TestHubPause_ALostSessionClosesBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.refuse["commands close"] = "29"
		hub.reply["report"] = `{"state":"running"}`
		lost, live := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
		a := &adoption{c: c, data: t.TempDir(), log: zap.NewNop(), beats: t.Context(), shared: &host.Host{},
			records: map[string]keeperOwner{lost: {run: lost, hosted: true, lostIssue: "gone"}}}
		assert.False(t, a.adopt(grant{run: lost, id: "session", epoch: 1}))
		_, err := c.Hello(t.Context(), &proto.Hello{})
		require.NoError(t, err)
		_, err = c.Readopt(proto.WithLeaseEpoch(t.Context(), 1), live, 1)
		require.NoError(t, err)
		assert.Equal(t, []time.Duration{0}, hub.taken("hello"), "the start goes on")
		c.later.Wait()

		closed := hub.taken("commands close")
		require.Len(t, closed, 1)
		assert.GreaterOrEqual(t, closed[0], 29*time.Second)
		calls := hub.all()
		assert.Equal(t, "report", calls[len(calls)-1].name, "the loss is reported after the close")
		assert.GreaterOrEqual(t, calls[len(calls)-1].at, closed[0])
	})
}
