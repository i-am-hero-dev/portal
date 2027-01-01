package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
)

// S1: what happens becomes ticks of one session, and what happens during a tick
// waits for the next one.
func TestTicks_EventsBecomeTicksOfOneSession(t *testing.T) {
	s, first := waitingSession(t)
	tick := s.tick("DEMO-2")
	require.Len(t, s.texts, 2)
	assert.Contains(t, tick, "DEMO-2")
	assert.Contains(t, tick, "Goal: DEMO-1")
	assert.Contains(t, tick, `"bob works on DEMO-9"`, "the state of the last tick")

	second := s.added(1)
	s.stored(first, second)
	s.working(&second)
	s.events = nil
	s.handOver("DEMO-3")
	s.handOver("DEMO-4")
	s.skip += tickLater
	s.wake()
	assert.Len(t, s.texts, 2, "nothing is sent into a tick")
	s.turnEnds(0.27, "<state>DEMO-2 is in review</state>")
	done := s.over(&second, 0.07, "DEMO-2 is in review")
	s.read.lastState, s.handled = &done, []bson.ObjectID{first.RunID, second.RunID}
	s.wake()
	require.Len(t, s.texts, 3)
	tick = s.texts[2]
	assert.Contains(t, tick, "DEMO-3")
	assert.Contains(t, tick, "DEMO-4")
	assert.NotContains(t, tick, "DEMO-2 was handed over")
	assert.Contains(t, tick, `"DEMO-2 is in review"`)
	assert.Equal(t, second.Through, s.betweenFor.Since, "read from where the last tick stopped")

	require.Len(t, s.started, 1, "one session")
	third := s.added(2)
	s.stored(first, done, third)
	s.working(&third)
	st := s.state()
	assert.Equal(t, orchestrator.StatusRunning, st.Status)
	assert.Equal(t, s.session(), st.Session.RunID)
	require.Len(t, s.wrote.added, 3)
	assert.Equal(t, st.Running.RunID, third.RunID)
	require.Len(t, s.ticks, 2, "the third tick is not over")
	assert.Equal(t, second.RunID, s.ticks[1].RunID)
	assert.InDelta(t, 0.07, s.ticks[1].USD, 0.0001, "the price of this tick alone")
	assert.InDelta(t, 0.20, s.ticks[0].USD, 0.0001)
	for i := range s.wrote.added {
		assert.Equal(t, s.session(), s.wrote.added[i].Host())
	}
	assert.Equal(t, 3, st.Price.Ticks)
	assert.Zero(t, st.Price.Runs)
}

// S2: the session dies in a tick, also one whose message was lost and that was
// stopped for its time. One new session gets the same events and the state that the
// last finished tick left.
func TestTicks_ADeadSessionResumesFromItsState(t *testing.T) {
	s, first := waitingSession(t)
	s.tick("DEMO-2")
	second := s.added(1)
	s.stored(first, second)
	s.working(&second)
	died := s.session()
	s.sessionEnds(false)
	second.EndedAt = s.now()
	s.stored(first, second)
	s.skip += 10 * time.Minute
	s.wake()
	require.Len(t, s.started, 2, "one new session")
	third := s.added(2)
	s.stored(first, second, third)
	s.working(&third)
	s.wake()
	require.Len(t, s.started, 2, "one new session")
	assert.NotEqual(t, died, s.session())
	text := s.texts[len(s.texts)-1]
	assert.Contains(t, text, "DEMO-2", "the tick that died is told again")
	assert.Contains(t, text, `"bob works on DEMO-9"`)
	assert.NotContains(t, text, "turned you on")
}

// The session dies between the end of a tick and the look at it: the tick counts.
func TestTicks_AnEndedTickIsNotToldAgain(t *testing.T) {
	s, first := waitingSession(t)
	s.tick("DEMO-2")
	second := s.added(1)
	s.stored(first, second)
	s.working(&second)
	s.turnEnds(0.30, "<state>later</state>")
	s.sessionEnds(false)
	require.Len(t, s.ticks, 2)
	assert.Equal(t, second.RunID, s.ticks[1].RunID)
	done := s.over(&second, 0.10, "later")
	s.stored(first, done)
	s.handled = []bson.ObjectID{first.RunID, second.RunID}
	s.events = nil // nothing after what that tick read
	s.skip += 10 * time.Minute
	s.wake()
	require.Len(t, s.started, 1, "nothing is left to tell")
	assert.Equal(t, done.Through, s.betweenFor.Since)
	s.handOver("DEMO-3")
	s.skip += tickLater
	s.wake()
	require.Len(t, s.started, 2)
	assert.NotContains(t, s.why(s.world), "DEMO-2")
}

func TestTicks_AnOutdatedSessionIsReplaced(t *testing.T) {
	for name, tc := range map[string]struct {
		outdate func(s *ticker)
		why     string
	}{
		"other rules":    {func(s *ticker) { s.read.runs[0].Rules, s.read.own[0].Rules = "old", "old" }, "the rules of the orchestrator changed"},
		"a day":          {func(s *ticker) { s.skip += runnermodel.OrchestratorSession }, "it is a day old"},
		"another member": {func(s *ticker) { s.live.OwnerID = "bob" }, "it runs for another member than the settings say"},
	} {
		t.Run(name, func(t *testing.T) {
			s, first := waitingSession(t)
			tc.outdate(s)
			s.tick("DEMO-2")
			assert.Equal(t, orchestrator.StatusWaiting, s.state().Status, "no turn is under way")
			require.Len(t, s.finished, 1)
			assert.Len(t, s.texts, 1)
			assert.Equal(t, []string{first.RunID.Hex() + " " + tc.why}, s.wrote.replaced)
			assert.Empty(t, s.wrote.notStarted)
			s.wake()
			require.Len(t, s.started, 1, "the old one is not over")
			s.sessionEnds(true)
			s.wake()
			require.Len(t, s.started, 2)
			assert.Contains(t, s.why(s.world), "DEMO-2")
		})
	}
}

// The session is in a turn after all: it goes on, and the next look ends it.
func TestTicks_ASessionThatCannotEndKeepsNoReason(t *testing.T) {
	s, _ := waitingSession(t)
	s.skip += runnermodel.OrchestratorSession
	s.finishErr = runner.ErrNotIdle
	s.tick("DEMO-2")
	require.Len(t, s.finished, 1)
	assert.Empty(t, s.wrote.replaced)
}

func TestTicks_SwitchedOffPausedAndStopped(t *testing.T) {
	for name, end := range map[string]func(s *ticker){
		"off": func(s *ticker) {
			in := worldInput()
			in.On = false
			s.save(in)
			assert.False(s.world.t, s.saved().set.On)
			s.set.On = false
		},
		"a pause": func(s *ticker) {
			require.NoError(s.world.t, s.svc.SetPaused(s.ctx, s.project, true))
			s.set.Paused = true
		},
	} {
		t.Run(name+" ends the session after its tick", func(t *testing.T) {
			s, first := waitingSession(t)
			s.tick("DEMO-2")
			second := s.added(1)
			s.stored(first, second)
			s.working(&second)
			end(s)
			assert.False(t, s.wake().Over, "its end is looked for")
			assert.Len(t, s.texts, 2)
			assert.Empty(t, s.finished, "not in its tick")
			s.turnEnds(0.3, "<state>done</state>")
			assert.False(t, s.wake().Over)
			require.Len(t, s.finished, 1)
			s.sessionEnds(true)
			assert.True(t, s.wake().Over)
			require.Len(t, s.started, 1)
		})
	}
	t.Run("the owner stops it while it waits", func(t *testing.T) {
		s, _ := waitingSession(t)
		require.NoError(t, s.svc.StopOwn(s.ctx, s.project))
		require.Equal(t, []bson.ObjectID{s.session()}, s.stopped)
		s.live.Stopping, s.live.Idle = true, false // as the runner domain stores it
		s.tick("DEMO-2")
		require.Len(t, s.started, 1)
		s.sessionEnds(false)
		s.wake()
		require.Len(t, s.started, 2)
		assert.Contains(t, s.why(s.world), "DEMO-2")
	})
}
