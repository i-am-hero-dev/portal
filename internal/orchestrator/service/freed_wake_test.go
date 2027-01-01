package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const freedStartsNow = "DEMO-2 can be started now"

// Which backs the events name, and how often, is read in storage; here is what a run is told.

func freedVerdict(change func(*model.Event)) model.Event {
	e := model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-2", Detail: taskmodel.ReviewBack, Status: taskmodel.StatusInProgress}
	if change != nil {
		change(&e)
	}
	return e
}

func (s *ticker) freeBack() model.Event {
	return model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Unheld: true, FreeAfter: s.now()}
}

func TestWake_ABackThatNobodyGot(t *testing.T) {
	s := newWakes(t)
	back := s.freeBack()
	s.happen(freedVerdict(nil), back)
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 got a review verdict: back")
	assert.Equal(t, 1, strings.Count(s.woke(), freedStartsNow))
	assert.Contains(t, s.woke(), "iamhero gives it to a free session")
	require.Len(t, s.newest().Log.Told, 1)
	assert.Equal(t, "DEMO-2", s.newest().Log.Told[0].TaskKey)
	assert.True(t, back.FreeAfter.Equal(s.newest().Log.Told[0].After))
	s.end(false)

	s.beat()
	require.Len(t, s.texts, 3, "that run was lost")
	assert.Contains(t, s.woke(), freedStartsNow)
}

func TestWake_ABackThatWasHandedOut(t *testing.T) {
	s := newWakes(t)
	s.happen(freedVerdict(func(e *model.Event) { e.AssignedTo = "one" }))
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 got a review verdict: back, and it is assigned to session one")
	assert.NotContains(t, s.woke(), freedStartsNow)
	assert.Empty(t, s.newest().Log.Told)
}

// A free back waits behind nobody's work, so no queue is asked for.
func TestWake_ABackThatNobodyGotIsNotQueued(t *testing.T) {
	s := newWakes(t)
	s.happen(freedVerdict(nil), s.freeBack())
	s.next()
	assert.Contains(t, s.woke(), freedStartsNow)
	assert.NotContains(t, s.woke(), "no session for tasks is free: assign")
}

func TestWake_ABackThatWasNotTaken(t *testing.T) {
	for name, tc := range map[string]struct {
		event model.Event
		want  string
	}{
		"ran out":  {model.Event{Kind: model.EventUntaken, TaskKey: "DEMO-2", SessionID: "one"}, "DEMO-2 was not taken in time by session one"},
		"silent":   {model.Event{Kind: model.EventDeclined, TaskKey: "DEMO-2", SessionID: "one", Quiet: true}, "session one went silent"},
		"declined": {model.Event{Kind: model.EventDeclined, TaskKey: "DEMO-2", SessionID: "one"}, "session one declined it"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newWakes(t)
			s.happen(freedVerdict(nil), tc.event, s.freeBack())
			s.next()
			require.Len(t, s.texts, 2)
			assert.Contains(t, s.woke(), tc.want)
			assert.Equal(t, 1, strings.Count(s.woke(), freedStartsNow))
			assert.NotContains(t, s.woke(), "no session for tasks is free: assign")
		})
	}
}

func TestWake_AStatusStepBackWithNobody(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventBack, TaskKey: "DEMO-2"}, model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Unheld: true})
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 came back from review")
	assert.Contains(t, s.woke(), freedStartsNow)
}

// A run that somebody starts by hand names no event, so it keeps no back as told.
func TestWake_ABackThatBecameFreeBeforeARunByHand(t *testing.T) {
	s := newWakes(t)
	s.happen(s.freeBack())
	_, err := s.svc.StartOwn(s.ctx, s.project, "by hand")
	require.NoError(t, err)
	assert.Empty(t, s.newest().Log.Told)
}

// The move itself is no news: a claimed one or a snooze starts no run.
func TestWake_AClaimedMoveOrASnoozeWakesNothing(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventMoved, TaskKey: "DEMO-2", Status: taskmodel.StatusInProgress})
	s.next()
	assert.Len(t, s.texts, 1, "no run")
}

func TestWake_AMoveToInProgressWithNoHolderCanBeStarted(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventMoved, TaskKey: "DEMO-2"}, model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Unheld: true})
	s.next()
	require.Len(t, s.texts, 2)
	assert.Equal(t, 1, strings.Count(s.woke(), freedStartsNow))
	s.end(true)
	s.next()
	assert.Len(t, s.texts, 2, "the next window tells it no more")
	s.readsAfterTheTold()
}

func TestWake_ClaimsThatWaitTakeNoSeat(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventIdle, SessionID: "s1"})
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "session s1 is free")
	assert.Contains(t, s.newest().Log.Woke, model.Reason{Kind: model.EventIdle, Who: "s1"}, "storage tells it once by this")
	s.end(true)
	s.next()
	assert.Len(t, s.texts, 2, "told once")
	s.readsAfterTheTold()
}
