package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// On a busy day an event starts each run and no heartbeat comes. Every run is told
// which tasks it can close, until they are closed.
func TestWake_EveryRunIsToldWhatCanBeClosed(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckUnclosed("DEMO-20", "", s.now()), stuckUnclosed("DEMO-21", "Missing is a passing answer to manual scenario S1", s.now())}
	const first = "close first, they have their ok and wait for nothing: DEMO-20;"
	for i, key := range []string{"DEMO-30", "DEMO-31"} {
		s.stuckHandOver(key)
		s.next()
		require.Len(t, s.texts, i+2)
		assert.Contains(t, s.woke(), first)
		assert.Contains(t, s.woke(), key+" was handed over for review")
		s.end(true)
	}
	s.stuck = s.stuck[1:]
	s.stuckHandOver("DEMO-32")
	s.next()
	assert.NotContains(t, s.woke(), "close first")
}

// While the task is worked on an ok starts no run. The one that put it in review
// again does.
func TestWake_AnOkThatReplacedABackStartsARun(t *testing.T) {
	s := newWakes(t)
	ok := func(key, status string) model.Event {
		return model.Event{Kind: model.EventVerdict, TaskKey: key, Detail: taskmodel.ReviewOK, Status: status}
	}
	s.happen(ok("DEMO-20", taskmodel.StatusInProgress))
	s.next()
	require.Len(t, s.texts, 1)

	s.happen(ok("DEMO-21", taskmodel.StatusReview))
	s.stuck = []model.Event{stuckUnclosed("DEMO-21", "", s.now())}
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "close first, they have their ok and wait for nothing: DEMO-21;")
	assert.Contains(t, s.woke(), "DEMO-21 got a review verdict: ok")
}

// What stands since a later moment, such as the end of a measuring window, is told again,
// also to a project whose runs were told of the task before.
func TestWake_AMeasuringWindowEnded(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{
		stuckUnclosed("DEMO-20", "Missing is a passing answer to manual scenario S3", s.now()),
		stuckUnclosed("DEMO-22", "Missing is a production check that passes", s.now()),
	}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-20 has its ok and is not closed. Missing is a passing answer to manual scenario S3 (now review)")
	s.finishTold(about(model.EventUnclosed, "DEMO-20"), about(model.EventUnclosed, "DEMO-22"))

	s.stuck[0].At, s.stuck[0].Detail = s.now().Add(time.Minute), "Missing is a measurement: its window on production ended"
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-20 has its ok and is not closed. Missing is a measurement: its window on production ended (now review)")
	assert.NotContains(t, s.woke(), "DEMO-22", "a run knows of it")
	s.finishTold(about(model.EventUnclosed, "DEMO-20"))
	s.beat()
	assert.Len(t, s.texts, 3, "a run knows of all")
}

// The heartbeat names a task that a run was told of before once more, when the
// owner answered and the task is still open.
func TestWake_AnAnswerIsToldOnce(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckUnclosed("DEMO-2", "", s.now())}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 has its ok, waits for nothing and is not closed")
	s.finishTold(about(model.EventUnclosed, "DEMO-2"))
	s.beat()
	require.Len(t, s.texts, 2, "a run knows of it")

	s.happen(model.Event{Kind: model.EventAnswer, TaskKey: "DEMO-2", Detail: "Q1", Status: taskmodel.StatusReview})
	s.stuck = []model.Event{stuckUnclosed("DEMO-2", "The owner answer Q1 came after the ok", s.now())}
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-2 has an answer of the owner to question Q1", "the answer itself starts a run")
	s.finishTold(about(model.EventAnswer, "DEMO-2"))
	s.beat()
	require.Len(t, s.texts, 4, "that run left the task open")
	assert.Contains(t, s.woke(), "DEMO-2 has its ok and is not closed. The owner answer Q1 came after the ok")
	s.finishTold(about(model.EventUnclosed, "DEMO-2"))
	s.beat()
	assert.Len(t, s.texts, 4, "a run knows of the answer")
}
