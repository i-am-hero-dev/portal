package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A closed task alone starts nothing, and the next run is told of it.
func TestWake_AClosingStartsNoRun(t *testing.T) {
	s := newWakes(t)
	s.happen(stuckClosed("DEMO-2", s.now()))
	s.next()
	require.Len(t, s.texts, 1)
	s.skip += 5 * time.Minute
	s.stuckHandOver("DEMO-3")
	s.skip += 5 * time.Second
	s.wake()
	require.Len(t, s.texts, 1, "the closing does not use up the wait for more")
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 was closed (done)")
	assert.Contains(t, s.woke(), "DEMO-3 was handed over")
}

// An answer on a closed task starts nothing either, and does not take the wait
// for more from a later event.
func TestWake_AnAnswerOnAClosedTask(t *testing.T) {
	s := newWakes(t)
	closed := s.now()
	s.skip += 10 * time.Second
	s.happen(model.Event{Kind: model.EventAnswer, TaskKey: "DEMO-2", Detail: "q1", Status: taskmodel.StatusDone, ClosedAt: closed})
	s.next()
	require.Len(t, s.texts, 1)
	s.skip += 5 * time.Minute
	s.stuckHandOver("DEMO-3")
	s.skip += 5 * time.Second
	s.wake()
	require.Len(t, s.texts, 1, "the hand-over waits its minute")
	s.skip += time.Minute
	s.wake()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 has an answer of the owner")
	assert.Contains(t, s.woke(), "DEMO-3 was handed over")
}

func TestWake_TheHeartbeatNamesWhatNeedsNobody(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckNobody("DEMO-3", s.now())}
	s.happen(stuckClosed("DEMO-2", s.now()))
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "the heartbeat: no run for 60 minutes")
	assert.Contains(t, s.woke(), "DEMO-2 was closed (done)")
}

// The orchestrator closes an epic by its own rule, once nothing of it is open: the
// closing that leaves it so starts a run.
func TestWake_TheLastClosingOfAnEpic(t *testing.T) {
	s := newWakes(t)
	s.happen(stuckClosed("DEMO-2", s.now()))
	s.next()
	require.Len(t, s.texts, 1, "another subtask is open")

	last := stuckClosed("DEMO-3", s.now())
	last.Leaves = true
	s.happen(last)
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-3 was closed (done)")
}

// With the goal done the heartbeat looks after the other open tasks. Without
// any it costs nothing, and new work starts a run as before.
func TestWake_NothingLeftAfterTheGoal(t *testing.T) {
	s := newWakes(t)
	s.tasks["DEMO-1"].Status = taskmodel.StatusDone
	next := s.beat()
	require.Len(t, s.texts, 1, "nothing is left")
	require.Len(t, s.wrote.checked, 1)
	s.set.CheckedAt = s.now() // as stored
	assert.WithinDuration(t, s.now().Add(time.Hour), next.At, time.Minute)
	s.due = s.now().Add(10 * time.Minute)
	next = s.wake()
	assert.WithinDuration(t, s.now().Add(10*time.Minute), next.At, 10*time.Second, "it does not sleep over the defer date")
	s.due = time.Time{}

	s.stuck = []model.Event{stuckNobody("DEMO-5", s.now())}
	s.beat()
	require.Len(t, s.texts, 2, "it may be stuck")
	s.end(true)

	s.stuck = nil
	s.tasks["DEMO-1"].Status = taskmodel.StatusInProgress
	s.beat()
	require.Len(t, s.texts, 2, "nothing is stuck")

	s.tasks["DEMO-1"].Status = taskmodel.StatusDone
	s.stuckHandOver("DEMO-4")
	s.next()
	assert.Len(t, s.texts, 3)
}
