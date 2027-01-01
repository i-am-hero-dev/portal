package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// coreBegun is a run for DEMO-2 on its computer.
func coreBegun(t *testing.T) *ticker {
	s := newWakes(t)
	coreTold(s, coreReview("DEMO-2"))
	return s
}

func coreNextRunGets(s *ticker, event string) {
	s.world.t.Helper()
	s.skip += 2 * time.Minute
	s.wake()
	require.Len(s.world.t, s.texts, 3)
	assert.Contains(s.world.t, s.woke(), event)
}

func TestWake_ARunThatDidNotStartFreesItsPlace(t *testing.T) {
	const notStarted = "the agent did not answer"
	s := coreBegun(t)
	ended := coreEnds(s)
	s.end(false)
	assert.Nil(t, s.state().Running)
	assert.Equal(t, []bson.ObjectID{s.newest().RunID}, *ended)
	coreNextRunGets(s, "DEMO-2 was handed over for review")

	bad, run := -1, coreHosted()
	written := coreReport(t, run, runner.Report{State: runnermodel.RunExited, ExitCode: &bad, Error: notStarted})
	assert.Equal(t, notStarted, written["reason"])
	run.State, run.ExitCode, run.Reason = runnermodel.RunExited, &bad, notStarted
	written = coreReport(t, run, runner.Report{State: runnermodel.RunCleaned})
	assert.Equal(t, runnermodel.RunCleaned, written["state"])
	assert.NotContains(t, written, "reason", "why it did not start stays")

	// Its computer says nothing more.
	silent := utc.Now().Add(-3 * time.Minute)
	run.LastBeatAt = &silent
	over, written := coreCheck(t, run)
	assert.True(t, over)
	assert.Equal(t, runnermodel.RunFailed, written["state"])
	assert.Contains(t, written["reason"], notStarted)
}

// Stop is pressed on a run that was read before its agent ended, or after.
func TestWake_AStopAtTheMomentTheAgentEnds(t *testing.T) {
	for name, readFirst := range map[string]string{"between read and write": runnermodel.RunRunning, "after it ended": runnermodel.RunExited} {
		t.Run(name, func(t *testing.T) {
			before, after := coreHosted(), coreHosted()
			before.State, after.ID, after.State = readFirst, before.ID, runnermodel.RunExited
			store := runnermocks.NewRunStorage(t)
			store.EXPECT().Get(mock.Anything, "alice", before.ID).Return(before, nil).Once()
			store.EXPECT().StopLive(mock.Anything, "alice", before.ID, mock.Anything).Return(false, nil).Once()
			store.EXPECT().Get(mock.Anything, "alice", before.ID).Return(after, nil).Once()
			err := coreRuns(t, store).StopOrchestrator(newOrch(t).ctx, before.ID)
			var known *errx.Error
			require.ErrorAs(t, err, &known)
			assert.Equal(t, errx.KindConflict, known.Kind())
			assert.Contains(t, known.Error(), "already ended")
		})
	}
}

// The computer answers the heartbeat, but does not end the agent. A person stopped it, so
// what it was started for is not given again.
func TestWake_AStopThatIsNotAnswered(t *testing.T) {
	s := coreBegun(t)
	coreLive(s)
	require.NoError(t, s.svc.StopOwn(s.ctx, s.project))
	assert.Equal(t, s.session(), s.stopped[0])
	s.end(true) // as Events.Handled counts a run that a person stopped
	coreGone(s)
	s.happen(coreReview("DEMO-3"))
	coreNextRunGets(s, "DEMO-3 was handed over for review")
	assert.NotContains(t, s.woke(), "DEMO-2", "a person stopped the run it was for")
	s.readsAfterTheTold()
}

func TestWake_ATimedOutRunLeavesItsEvents(t *testing.T) {
	killed, done := -1, 0
	for name, c := range map[string]struct {
		code    *int
		why     string
		state   string
		reason  any
		renamed bool
	}{
		"its agent hung":                {&killed, "Stopped by owner", runnermodel.RunFailed, runnermodel.OrchestratorTimedOut, true},
		"its computer cannot end it":    {&killed, "Stopped by owner. Its agent does not answer", runnermodel.RunFailed, runnermodel.OrchestratorTimedOut + ". Its agent does not answer", true},
		"its turn ended at that moment": {&done, "", runnermodel.RunCleaned, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			run, now := coreHosted(), utc.Now()
			run.State, run.CancelRequested, run.ExitCode = runnermodel.RunExited, true, c.code
			run.Orchestrator.OverdueAt, run.Orchestrator.TimedOut = &now, true
			written := coreReport(t, run, runner.Report{State: runnermodel.RunCleaned, ExitCode: c.code, Error: c.why})
			assert.Equal(t, c.state, written["state"])
			assert.Equal(t, c.reason, written["reason"])

			s := coreBegun(t)
			s.end(!c.renamed) // Events.Handled: only one that finished its turn
			s.skip += 2 * time.Minute
			s.wake()
			if !c.renamed {
				require.Len(t, s.texts, 2, "it handled them")
				s.readsAfterTheTold()
				return
			}
			require.Len(t, s.texts, 3)
			assert.Contains(t, s.woke(), "DEMO-2 was handed over for review")
		})
	}
}

// Nothing comes back from the computer: the run does not wait for it.
func TestWake_AnOverdueRunThatIsNotEnded(t *testing.T) {
	run, asked := coreHosted(), utc.Now().Add(-6*time.Minute)
	run.CancelRequested, run.Orchestrator.OverdueAt, run.Orchestrator.TimedOut = true, &asked, true
	over, written := coreCheck(t, run)
	assert.True(t, over)
	assert.Equal(t, runnermodel.RunFailed, written["state"])
	assert.Equal(t, runnermodel.OrchestratorNotEnded, written["reason"])

	s := coreBegun(t)
	s.end(false)
	coreNextRunGets(s, "DEMO-2 was handed over for review")
}

// A person stopped a run that took too long: it ends as stopped, not as timed out.
func TestWake_AStopByAPersonAtTheTimeLimit(t *testing.T) {
	killed, run, now := -1, coreHosted(), utc.Now()
	run.CancelRequested, run.Orchestrator.OverdueAt = true, &now
	written := coreReport(t, run, runner.Report{State: runnermodel.RunExited, ExitCode: &killed, Error: "Stopped by owner"})
	assert.Equal(t, runnermodel.RunExited, written["state"])
	assert.Equal(t, "Stopped by owner", written["reason"])

	s := coreBegun(t)
	s.end(true)
	s.skip += 2 * time.Minute
	s.wake()
	assert.Len(t, s.texts, 2, "the work that a person stopped is not given again")
	s.readsAfterTheTold()
}

// Scenario S1: what woke a run that nobody took wakes the next one.
func TestWake_ARunNobodyTookLeavesItsEvents(t *testing.T) {
	run := coreHosted()
	run.State, run.CreatedAt, run.LastBeatAt, run.RunnerID, run.KeeperSession = runnermodel.RunQueued, utc.Now().Add(-11*time.Minute), nil, nil, false
	over, written := coreCheck(t, run)
	assert.True(t, over)
	assert.Equal(t, runnermodel.RunFailed, written["state"])
	assert.Contains(t, written["reason"], "no runner took it within 10 minutes")

	s := newWakes(t)
	nobodyTakes := func() { s.end(false); s.skip += 11 * time.Minute }
	assert.Contains(t, coreTold(s, coreEvent(model.EventBack, "DEMO-2")), "DEMO-2 came back from review")
	nobodyTakes()
	s.wake()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-2 came back from review")
	nobodyTakes()
	why := coreTold(s, coreReview("DEMO-3"))
	assert.Contains(t, why, "DEMO-2 came back from review")
	assert.Contains(t, why, "DEMO-3 was handed over for review")
	s.end(true)
	s.next()
	require.Len(t, s.texts, 4, "a run that finished had them")
	s.readsAfterTheTold()
}

// A run that was not picked up leaves what it was told of a silent session.
func TestWake_ASilentSessionIsToldAfterItsComputerSlept(t *testing.T) {
	s := newWakes(t)
	silent := model.Event{Kind: model.EventStuck, TaskKey: "DEMO-2", SessionID: "s7"}
	const line = "DEMO-2 may be stuck: session s7 went silent"
	assert.Contains(t, coreTold(s, silent), line)
	assert.Contains(t, s.newest().Log.Woke, model.Reason{Kind: model.EventStuck, TaskKey: "DEMO-2", Who: "s7"})
	s.end(false)
	s.skip += 11 * time.Minute
	s.wake()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), line)
}
