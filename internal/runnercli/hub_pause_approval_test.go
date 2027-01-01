package runnercli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func TestHubPause_ThePendingApprovalIsAskedAfterTheNamedTime(t *testing.T) {
	var asked, cards atomic.Int32
	var refuse atomic.Bool
	refuse.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q proto.ApprovalExchange
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		asked.Add(1)
		if q.Op == proto.ApprovalSync && refuse.Swap(false) {
			w.Header().Set("Retry-After", "9")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if q.Op == proto.ApprovalSync {
			cards.Add(int32(len(q.Pending))) //nolint:gosec // one request
		}
		_, _ = w.Write([]byte("{}")) //nolint:errcheck // the client sees a cut answer
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "token")
	var moved atomic.Int64
	start := utc.Now()
	c.pause.now = func() time.Time { return start.Add(time.Duration(moved.Load())) }
	pool := &keeperPool{hub: c, log: zap.NewNop()}
	s, relay := &askingSession{}, &approvalRelay{codex: true} // a request without a source counts
	relay.learn(&agent.Event{})
	relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
	ctx, run := proto.WithLeaseEpoch(t.Context(), 1), bson.NewObjectID().Hex()
	require.NoError(t, relay.sync(ctx, pool, s, run, "session", 1))
	before := asked.Load()
	moved.Store(int64(8 * time.Second))
	// The rules may be asked for first: the refusal is then the error of sync, as the hub's is.
	err := relay.sync(ctx, pool, s, run, "session", 1)
	t.Log(err)
	assert.Equal(t, before, asked.Load(), "nothing is sent before the named time")
	moved.Store(int64(11 * time.Second))
	relay.after = time.Time{} // the relay's own wait is tested apart
	require.NoError(t, relay.sync(ctx, pool, s, run, "session", 1))
	assert.Positive(t, cards.Load())
}
