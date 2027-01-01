package mg

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
)

func TestOpStats_CountsOnlyCommandsOfItsContext(t *testing.T) {
	m := statsMonitor(nil)
	ctx, stats := WithOpStats(context.Background())

	ok := &event.CommandSucceededEvent{CommandFinishedEvent: event.CommandFinishedEvent{Duration: 3 * time.Millisecond}}
	failed := &event.CommandFailedEvent{CommandFinishedEvent: event.CommandFinishedEvent{Duration: 2 * time.Millisecond}}
	m.Succeeded(ctx, ok)
	m.Failed(ctx, failed)
	// A command of another request (or a background job) must not count.
	m.Succeeded(context.Background(), ok)

	assert.Equal(t, int64(2), stats.Ops())
	assert.Equal(t, 5*time.Millisecond, stats.Time())
}

// The longest command is named with its collection and nothing of its data.
func TestOpStats_Slowest(t *testing.T) {
	m := statsMonitor(nil)
	ctx, stats := WithOpStats(context.Background())
	_, ok := stats.Slowest()
	assert.False(t, ok, "no command yet")

	reply, err := bson.Marshal(bson.D{{Key: "cursor", Value: bson.D{
		{Key: "firstBatch", Value: bson.A{bson.D{{Key: "title", Value: "private"}}}}, {Key: "id", Value: int64(0)}, {Key: "ns", Value: "app.tasks"},
	}}})
	require.NoError(t, err)
	done := func(name string, d time.Duration, reply bson.Raw) {
		m.Succeeded(ctx, &event.CommandSucceededEvent{CommandFinishedEvent: event.CommandFinishedEvent{CommandName: name, Duration: d}, Reply: reply})
	}
	done("update", time.Millisecond, nil)
	slow, _ := stats.Slowest()
	assert.Equal(t, SlowOp{Command: "update", Time: time.Millisecond}, slow)
	done("find", 9*time.Millisecond, reply)
	done("aggregate", 2*time.Millisecond, reply)
	slow, _ = stats.Slowest()
	assert.Equal(t, SlowOp{Command: "find tasks", Time: 9 * time.Millisecond}, slow)
}

// Commands that ran side by side count once in the wait, and the trace is in the order
// in which they began, not in which they ended.
func TestOpStats_TraceAndWait(t *testing.T) {
	at := func(name string, from, to int) ran {
		return ran{command: name, from: time.Duration(from) * time.Millisecond, to: time.Duration(to) * time.Millisecond}
	}
	s := &OpStats{trace: []ran{at("find projects", 2, 5), at("find tasks", 1, 11), at("count tasks", 10, 13), at("find deliveries", 20, 24)}}
	s.ops.Store(4)
	trace, left := s.Trace()
	assert.Equal(t, []string{"find tasks 1.0+10.0", "find projects 2.0+3.0", "count tasks 10.0+3.0", "find deliveries 20.0+4.0"}, trace)
	assert.Zero(t, left)
	assert.Equal(t, 16*time.Millisecond, s.Wait())
}

func TestOpStats_TheTraceHasALimit(t *testing.T) {
	m := statsMonitor(nil)
	ctx, stats := WithOpStats(context.Background())
	for range maxTrace + 2 {
		m.Succeeded(ctx, &event.CommandSucceededEvent{CommandFinishedEvent: event.CommandFinishedEvent{CommandName: "find", Duration: time.Microsecond}})
	}
	m.Succeeded(ctx, &event.CommandSucceededEvent{CommandFinishedEvent: event.CommandFinishedEvent{CommandName: "update", Duration: time.Second}})
	trace, left := stats.Trace()
	assert.Len(t, trace, maxTrace)
	assert.Equal(t, 3, left)
	assert.Equal(t, int64(maxTrace+3), stats.Ops())
	slow, _ := stats.Slowest()
	assert.Equal(t, "update", slow.Command, "the longest is known also when the trace is full")
}
