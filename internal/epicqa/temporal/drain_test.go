package temporal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A batch slower than the time of a pass ends at the deadline, inside the batch: the rows
// it did not reach stay marked for the next minute, and the pass is no failure, so
// Temporal does not retry it.
func TestSweep_ASlowBatchEndsAtTheDeadline(t *testing.T) {
	was := drainTime
	drainTime = 60 * time.Millisecond
	t.Cleanup(func() { drainTime = was })

	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}, slow: 20 * time.Millisecond}
	ev := b.events()
	ids := make([]bson.ObjectID, 20)
	for i := range ids {
		ids[i] = bson.NewObjectID()
	}
	require.NoError(t, ev.Pending.Mark(t.Context(), "acme", ids, "", utc.Now()))
	started := utc.Now()
	require.NoError(t, (&Sweep{Events: ev}).drain(t.Context()))
	assert.Less(t, utc.Now().Sub(started), 300*time.Millisecond, "not the 400 ms of the whole batch")
	assert.NotEmpty(t, b.out.rows, "the rows not reached stay")
	assert.Less(t, len(b.out.rows), len(ids), "those it reached are cleared")
}

// Done after an ask that Temporal took, and Later after one it refused, have the deadline
// of the pass, the one List had. A write stuck past it is cut there: its row stays
// marked, and the pass ends without an error to retry.
func TestSweep_SettlesOnlyWithinThePass(t *testing.T) {
	was := drainTime
	drainTime = 50 * time.Millisecond
	t.Cleanup(func() { drainTime = was })

	for name, fail := range map[string]error{"Done": nil, "Later": errAway} {
		t.Run(name, func(t *testing.T) {
			b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}, fail: fail}
			ev := b.events()
			b.out.hold = true
			epic := b.add(nil, taskmodel.StatusReview)
			b.add(epic, taskmodel.StatusDone)
			require.NoError(t, ev.Pending.Mark(t.Context(), "acme", []bson.ObjectID{epic.ID}, "", utc.Now()))
			started := utc.Now()
			require.NoError(t, (&Sweep{Events: ev}).drain(t.Context()), "no retry")
			assert.Less(t, utc.Now().Sub(started), 500*time.Millisecond, "cut at the pass, not by the watchdog")
			require.Len(t, b.out.wrote, 1)
			assert.Equal(t, b.out.listed[0], b.out.wrote[0], "the deadline of the pass")
			assert.Len(t, b.out.rows, 1, "the row stays marked")
		})
	}
}
