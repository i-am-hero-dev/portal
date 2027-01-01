package service_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Nothing looked at the project for longer than runs are counted: what a run
// was told stays told, and what happened after that is not lost.
func TestWake_AfterALongSilence(t *testing.T) {
	for _, days := range []int{31, 400} {
		s := newWakes(t)
		s.stuckHandOver("DEMO-2")
		s.next()
		s.end(true)
		s.stuck = []model.Event{stuckUnreviewed("DEMO-2", s.now())}
		s.skip += time.Duration(days) * 24 * time.Hour
		s.wake()
		require.Len(t, s.texts, 3)
		s.readsAfterTheTold()
		assert.Contains(t, s.woke(), "the heartbeat:")
		assert.NotContains(t, s.woke(), "DEMO-2 was handed over")
		s.end(true)

		s.stuck = nil
		s.skip += time.Duration(days) * 24 * time.Hour
		s.stuckHandOver("DEMO-3")
		s.next()
		require.Len(t, s.texts, 4)
		assert.Contains(t, s.woke(), "DEMO-3 was handed over")
		assert.NotContains(t, s.woke(), "DEMO-2 was handed over")
		assert.NotContains(t, s.woke(), "turned you on")
	}
}

// Many runs in a row did not finish: the last that did is still found.
func TestWake_ManyLostRuns(t *testing.T) {
	s := newWakes(t)
	s.stuckHandOver("DEMO-2")
	s.next()
	s.end(true)
	var lost []model.Run // the newest first
	for range 120 {
		s.skip += time.Minute
		lost = slices.Insert(lost, 0, model.Run{ProjectID: s.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: s.now(), Through: s.now()})
	}
	last := slices.Concat(lost[100:], s.read.own[:1]) // the one that finished is behind them
	s.ownBatches(lost[:50], lost[50:100], last)
	s.stuckHandOver("DEMO-3")
	next := s.next()
	assert.WithinDuration(t, s.now().Add(time.Hour-later), next.At, time.Minute, "the longest wait is the heartbeat")
	s.skip += time.Hour
	s.ownBatches(lost[:50], lost[50:100], last)
	s.wake()
	s.readsAfterTheTold() // it read on, batch by batch
	assert.Contains(t, s.woke(), "DEMO-3 was handed over")
	assert.NotContains(t, s.woke(), "DEMO-2 was handed over")
}

// A goal that is done does not end the work of the project; one that was
// cancelled does, until the owner sets another.
func TestWake_GoesOnWhenTheGoalIsDone(t *testing.T) {
	s := newWakes(t)
	const done = "It is done: work on the other open tasks"
	assert.NotContains(t, s.started[0].Prompt, done)

	s.tasks["DEMO-1"].Status = taskmodel.StatusDone
	s.stuckHandOver("DEMO-2")
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, stuckWhy(s.started[1].Prompt), "DEMO-2 was handed over")
	assert.Contains(t, s.started[1].Prompt, done)
	s.end(true)

	s.tasks["DEMO-1"].Status = taskmodel.StatusCancelled
	s.stuckHandOver("DEMO-3")
	s.next()
	assert.Len(t, s.texts, 2)
	require.NotEmpty(t, s.wrote.notStarted)
	assert.Contains(t, s.wrote.notStarted[len(s.wrote.notStarted)-1], "the goal DEMO-1 is cancelled")
}
