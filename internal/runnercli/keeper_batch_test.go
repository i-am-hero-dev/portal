package runnercli

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// One request went out for each event before: a busy minute now takes far fewer, each
// event once, in order, and none waits longer than gatherFor.
func TestBatches_ABusyMinuteTakesFewerRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const events = 720 // twelve a second
		in, sent := make(chan agent.Event), map[int64]time.Time{}
		out := batches(t.Context(), in, gatherFor)
		go func() {
			defer close(in)
			for seq := int64(1); seq <= events; seq++ {
				time.Sleep(time.Minute / events)
				sent[seq] = utc.Now()
				in <- agent.Event{Seq: seq, Kind: []agent.EventKind{agent.EventText, agent.EventToolUse, agent.EventToolResult}[seq%3]}
			}
		}()
		requests, next := 0, int64(1)
		for batch := range out {
			requests++
			for _, e := range batch {
				require.Equal(t, next, e.Seq)
				assert.LessOrEqual(t, utc.Now().Sub(sent[e.Seq]), gatherFor)
				next++
			}
		}
		assert.EqualValues(t, events+1, next)
		assert.LessOrEqual(t, requests, events/2)
		assert.LessOrEqual(t, requests, 61)
	})
}

// A request for approval, the end of a turn and the like take no time, nor does what waits.
func TestBatches_AnUrgentEventLeavesAtOnce(t *testing.T) {
	for _, kind := range []agent.EventKind{agent.EventApproval, agent.EventApprovalDone, agent.EventAccepted, agent.EventTurnEnd, agent.EventStarted,
		agent.EventStopped, agent.EventExited, agent.EventIntervention, "a_new_kind"} {
		synctest.Test(t, func(t *testing.T) {
			in := make(chan agent.Event, 2)
			in <- agent.Event{Seq: 1, Kind: agent.EventText}
			in <- agent.Event{Seq: 2, Kind: kind}
			started := utc.Now()
			ctx, end := context.WithCancel(t.Context())
			defer end()
			assert.Len(t, <-batches(ctx, in, gatherFor), 2, kind)
			assert.Zero(t, utc.Now().Sub(started), kind)
		})
	}
	synctest.Test(t, func(t *testing.T) { // an error of a quiet kind is urgent too
		in := make(chan agent.Event, 1)
		in <- agent.Event{Seq: 1, Kind: agent.EventOther, Err: "history gap"}
		started := utc.Now()
		ctx, end := context.WithCancel(t.Context())
		defer end()
		assert.Len(t, <-batches(ctx, in, gatherFor), 1)
		assert.Zero(t, utc.Now().Sub(started))
	})
}

// While the hub takes nothing a batch grows to the most it takes, and the end of the
// stream sends what is left.
func TestBatches_GrowsToTheHubsMostAndFlushesAtTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := make(chan agent.Event, proto.MaxSessionEvents+1)
		for seq := range int64(proto.MaxSessionEvents + 1) {
			in <- agent.Event{Seq: seq + 1, Kind: agent.EventText}
		}
		close(in)
		out := batches(t.Context(), in, gatherFor)
		synctest.Wait()
		started := utc.Now()
		assert.Len(t, <-out, proto.MaxSessionEvents)
		assert.Len(t, <-out, 1)
		assert.Zero(t, utc.Now().Sub(started))
		_, open := <-out
		assert.False(t, open)
	})
}
