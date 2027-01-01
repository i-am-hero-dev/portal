package tierpredict_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tierpredict/mocks"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

type sweepRig struct {
	ctx     context.Context
	tasks   []*taskmodel.Task
	taskSvc *mocks.Tasks
	world   *taskState
	store   *mocks.Store
	runs    *runState
	tiers   *tierState
	tc      *fakeTemporal
	sweeper *Sweeper
}

func newSweepRig(t *testing.T, n int) *sweepRig {
	t.Helper()
	r := &sweepRig{ctx: context.Background(), tc: &fakeTemporal{}}
	r.store, r.runs = newRunStore(t)
	for range n {
		r.tasks = append(r.tasks, &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "u1", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Description: longText})
	}
	r.taskSvc, r.world = newTasks(t, r.tasks...)
	r.tiers = newTiers(t, nil, r.world)
	starter := NewStarter(r.tc, "q", r.tiers.mock, r.store, zap.NewNop()).WithRepoReason(func(context.Context, bson.ObjectID) (string, error) {
		return "set the default repo", nil
	})
	r.sweeper = &Sweeper{Tasks: newUnpredicted(t, r.tasks), Store: r.store, Starter: starter, Log: zap.NewNop()}
	return r
}

func (r *sweepRig) latest(t *testing.T) *Run {
	t.Helper()
	run := r.runs.newest(r.tasks[0].ID.Hex())
	require.NotNil(t, run)
	return run
}

// A task whose prediction was never started gets one, and the next pass leaves
// the running one alone.
func TestSweep_StartsAMissingPredictionOnce(t *testing.T) {
	r := newSweepRig(t, 1)
	require.NoError(t, r.sweeper.Run(r.ctx))
	require.Len(t, r.tc.started, 2)
	in := r.tc.started[1].(Input)
	assert.Equal(t, TriggerRetry, in.Trigger)
	assert.Equal(t, "u1", in.TenantID)
	assert.Equal(t, in.Gen, r.tasks[0].Tier.StartedGen)

	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 2)
}

// While the project has no repo in force the reason is stored, once; when the
// default repo is set the task is predicted.
func TestSweep_StoresTheReasonAndPredictsWhenItIsGone(t *testing.T) {
	r := newSweepRig(t, 1)
	r.tiers.off = true
	require.NoError(t, r.sweeper.Run(r.ctx))
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Empty(t, r.tc.started)
	require.Len(t, r.runs.runs, 1, "the same reason is stored once")
	assert.Equal(t, StateSkipped, r.latest(t).State)
	why, err := r.sweeper.Starter.WhyNone(r.ctx, r.tasks[0].ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "not predicted: set the default repo", why)

	r.tiers.off = false
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 2)
}

// A failed run is tried again after a wait that doubles with each failure.
func TestSweep_FailedRunWaitsLongerEachTime(t *testing.T) {
	r := newSweepRig(t, 1)
	require.NoError(t, r.sweeper.Run(r.ctx))
	fail := func(age time.Duration) {
		run := r.latest(t)
		run.State, run.StartedAt = StateDropped, utc.Now().Add(-age)
	}
	fail(50 * time.Minute)
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 2, "too early")
	fail(70 * time.Minute)
	require.NoError(t, r.sweeper.Run(r.ctx))
	require.Len(t, r.tc.started, 4)
	assert.Equal(t, 1, r.latest(t).Tries)
	fail(70 * time.Minute)
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 4, "the second failure waits two hours")
	fail(130 * time.Minute)
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 6)

	assert.Equal(t, time.Hour, RetryWait(0))
	assert.Equal(t, 24*time.Hour, RetryWait(500))
}

func TestDue(t *testing.T) {
	now := utc.Now()
	full, short := &taskmodel.Task{Description: longText}, &taskmodel.Task{Description: "fix it"}
	for name, c := range map[string]struct {
		task *taskmodel.Task
		run  *Run
		want string
	}{
		"no run":                     {full, nil, "no_run"},
		"still running":              {full, &Run{State: StateRunning, StartedAt: now.Add(-20 * time.Minute)}, ""},
		"stuck":                      {full, &Run{State: StateRunning, StartedAt: now.Add(-31 * time.Minute)}, "stuck"},
		"stuck while writing":        {full, &Run{State: StateApplying, StartedAt: now.Add(-31 * time.Minute)}, "stuck"},
		"still too short":            {short, &Run{State: StateSkipped, Note: Skip(short)}, ""},
		"described since":            {full, &Run{State: StateSkipped, Note: Skip(short)}, "reason_gone"},
		"no single tier":             {full, &Run{State: StateApplied, StartedAt: now.Add(-time.Hour * 99)}, ""},
		"the owner refused a split":  {full, &Run{State: StateRefused, StartedAt: now.Add(-time.Hour * 99)}, ""},
		"discarded, tier taken back": {full, &Run{State: StateDiscarded, StartedAt: now.Add(-2 * time.Hour)}, "failed"},
	} {
		why, _ := Due(c.task, c.run, "", now)
		assert.Equal(t, c.want, why, name)
	}
}

// One pass starts a bounded number, the next ones take the rest.
func TestSweep_PassIsBounded(t *testing.T) {
	r := newSweepRig(t, SweepPage+5)
	for _, want := range []int{SweepStarts, 2 * SweepStarts, SweepPage + 5, SweepPage + 5} {
		require.NoError(t, r.sweeper.Run(r.ctx))
		assert.Len(t, r.tc.started, 2*want)
	}
}

// A prediction somebody else starts between the read and the claim goes on.
func TestStarter_RetryLeavesANewerPredictionAlone(t *testing.T) {
	r := newSweepRig(t, 1)
	read := *r.tasks[0]
	require.NoError(t, r.sweeper.Starter.Predict(tenant.Set(r.ctx, "u1"), r.tasks[0]))
	did, err := r.sweeper.Starter.Retry(tenant.Set(r.ctx, "u1"), &read, 0, "")
	require.NoError(t, err)
	assert.False(t, did)
	assert.Len(t, r.tc.started, 2)
	assert.Len(t, r.runs.runs, 1)
}

func TestSweep_OneFailureDoesNotStopTheOthers(t *testing.T) {
	r := newSweepRig(t, 3)
	r.tc.err = errors.New("down")
	require.Error(t, r.sweeper.Run(r.ctx))
	assert.Len(t, r.tc.started, 6, "each was tried")
	assert.Equal(t, StateDropped, r.latest(t).State, "and has a stored reason")
}

func TestSweep_OffDoesNothing(t *testing.T) {
	r := newSweepRig(t, 1)
	r.sweeper.Starter = nil
	require.NoError(t, r.sweeper.Run(r.ctx))
	assert.Empty(t, r.runs.runs)
}

func TestSweepWorkflow_RunsOnePass(t *testing.T) {
	env := temporaltest.NewEnv()
	r := newSweepRig(t, 1)
	RegisterSweep(env, r.sweeper)
	env.ExecuteWorkflow(SweepName)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	assert.Len(t, r.tc.started, 2)
}

// A run whose project lost its repo after the start ends with a reason.
func TestRun_ProjectWithoutRepoEndsTheRun(t *testing.T) {
	r := newRig(t, longText)
	r.tiers.off = true
	require.NoError(t, r.p.Run(r.ctx, r.in))
	assert.Equal(t, StateSkipped, r.state(t))
}

func TestWhyNone_MixedTaskWithNoSingleTier(t *testing.T) {
	run := &Run{State: StateApplied, Parts: []Part{{ID: "a"}}}
	assert.Equal(t, NoSingleTier, run.WhyNone())
	assert.Equal(t, NoSingleTier, run.Text())
	assert.Equal(t, "predicted by the model", (&Run{State: StateApplied, Tier: "fix"}).Text())
}
