package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/turnlimit"
	"iamhero.dev/pkg/tenant"
)

// The computer says that the agent is gone after the stop, in more or less words.
func TestEndTimedOut_ASilentRun(t *testing.T) {
	killed, done := -1, 0
	state := func(s string) bson.E { return bson.E{Key: "state", Value: s} }
	reason := func(s string) bson.E { return bson.E{Key: reasonField, Value: s} }
	for name, c := range map[string]struct {
		was  string
		rep  runner.Report
		said []bson.E
		want bson.D
	}{
		"stopped by owner": {model.RunRunning, runner.Report{State: model.RunExited, ExitCode: &killed, Error: "Stopped by owner"}, []bson.E{reason("Stopped by owner")},
			bson.D{state(model.RunExited), reason(model.OrchestratorSilent)}},
		"without a reason": {model.RunRunning, runner.Report{State: model.RunExited, ExitCode: &killed}, nil,
			bson.D{state(model.RunExited), reason(model.OrchestratorSilent)}},
		"cleaned up after that": {model.RunExited, runner.Report{State: model.RunCleaned}, nil,
			bson.D{state(model.RunFailed)}},
		"a heartbeat meanwhile": {model.RunRunning, runner.Report{State: model.RunRunning}, nil, bson.D{state(model.RunRunning)}},
		"its turn ended well":   {model.RunRunning, runner.Report{State: model.RunExited, ExitCode: &done}, nil, bson.D{state(model.RunExited)}},
	} {
		t.Run(name, func(t *testing.T) {
			prev := &model.Run{State: c.was}
			prev.Orchestrator = &model.OrchestratorJob{TimedOut: true, Silent: true}
			assert.Equal(t, c.want, endTimedOut(prev, &c.rep, append(bson.D{state(c.rep.State)}, c.said...)))
		})
	}
}

// The wake of a project ends a silent turn by itself, also when Temporal cannot be reached.
func TestWatch_EndsASilentTurn(t *testing.T) {
	start := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	at, away := start, errors.New("no temporal")
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", State: model.RunRunning, CreatedAt: start}
	r.Orchestrator = &model.OrchestratorJob{Tick: &model.Tick{ID: bson.NewObjectID(), At: start, TakenAt: &start, Watched: true}}
	runs, flows := mocks.NewRunStorage(t), mocks.NewWorkflows(t)
	runs.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil)
	flows.EXPECT().StartRun(mock.Anything, r).Return(away)
	own := &OrchestratorRuns{Runs: runs, Workflows: flows, Log: zap.NewNop(), Limit: &turnlimit.Limit{Runs: runs, Now: func() time.Time { return at }, Announce: func(context.Context, *model.Run) {}}}
	watch := func(after time.Duration) bool {
		t.Helper()
		at = start.Add(after)
		closed, err := own.Watch(tenant.Set(t.Context(), "alice"), r.ID)
		require.ErrorIs(t, err, away)
		return closed
	}
	assert.False(t, watch(10*time.Minute-time.Second))

	asked := start.Add(10 * time.Minute)
	runs.EXPECT().StopOverdue(mock.Anything, r, asked).Return(true, nil).Once()
	assert.False(t, watch(10*time.Minute))
	r.Orchestrator.OverdueAt, r.Orchestrator.TimedOut, r.Orchestrator.Silent = &asked, true, true
	assert.False(t, watch(15*time.Minute-time.Second))

	runs.EXPECT().CloseOverdue(mock.Anything, r, model.OrchestratorSilentNotEnded, start.Add(15*time.Minute)).Return(true, nil).Once()
	assert.True(t, watch(15*time.Minute))
}
