package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestWake_AHoldEndedAndNobodyHasTheTask(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Status: taskmodel.StatusInProgress, Unheld: true})
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 can be started now")
	s.end(false)
	s.next()
	require.Len(t, s.texts, 3, "that run was lost")
	assert.Contains(t, s.woke(), "DEMO-2 can be started now")
	s.end(true)
	s.next()
	assert.Len(t, s.texts, 3, "a run that finished was told")
	s.readsAfterTheTold()
}

// The assignment ran out during the hold: that is told, and that the task can be started.
func TestWake_AnAssignmentRanOutDuringTheHold(t *testing.T) {
	s := newWakes(t)
	s.happen(
		model.Event{Kind: model.EventUntaken, TaskKey: "DEMO-2", SessionID: "s1", Status: taskmodel.StatusInProgress},
		model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Status: taskmodel.StatusInProgress, Unheld: true},
	)
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 was not taken in time by session s1")
	assert.Equal(t, 1, strings.Count(s.woke(), "DEMO-2 can be started now"))
}

// pullsWaits is a task that waits for a reviewer since at, as the check finds it.
func pullsWaits(key string, at time.Time) model.Event {
	return model.Event{Kind: model.EventUnreviewed, At: at, TaskKey: key, Status: taskmodel.StatusReview}
}

func TestWake_AHoldEndedInReview(t *testing.T) {
	s := newWakes(t)
	ended := pullsWaits("DEMO-2", s.now())
	s.happen(ended)
	s.stuck = []model.Event{ended}
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 is in review and nobody reviews it")
	s.finishTold(about(model.EventUnreviewed, "DEMO-2"))
	s.beat()
	assert.Len(t, s.texts, 2, "the heartbeat knows that a run was told")
}

// Events start runs all the time, so no heartbeat comes: they name what waits for a reviewer.
func TestWake_ARunIsToldOfAnOverlookedReview(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{pullsWaits("DEMO-2", s.now().Add(-12*time.Hour))}
	review := func(key string) {
		s.handOver(key)
		s.stuck = append(s.stuck, pullsWaits(key, s.now()))
	}
	review("DEMO-3")
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 is in review and nobody reviews it")
	assert.NotContains(t, s.woke(), "DEMO-3 is in review and nobody reviews it", "it has its own event")
	s.finishTold(about(model.EventUnreviewed, "DEMO-2"), about(model.EventReview, "DEMO-3"))
	review("DEMO-4")
	s.next()
	require.Len(t, s.texts, 3)
	assert.NotContains(t, s.woke(), "DEMO-2", "a run was told")
	assert.NotContains(t, s.woke(), "DEMO-3", "it did not wait for 15 minutes yet")
	s.finishTold(about(model.EventReview, "DEMO-4"))
	s.skip += 15 * time.Minute
	review("DEMO-5")
	s.next()
	require.Len(t, s.texts, 4)
	assert.Contains(t, s.woke(), "DEMO-3 is in review and nobody reviews it", "the run that was told of the hand-over passed over it")
}
