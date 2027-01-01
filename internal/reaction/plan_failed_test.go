package reaction

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/temporaltest"
)

// closedLater runs a plan that fails for ever; the task is closed after an hour.
func (p *planned) closedLater(t *testing.T) {
	t.Helper()
	was := p.d.status
	p.asked(t, func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { p.d.status = taskmodel.StatusDone }, time.Hour)
	})
	p.d.status = was
}

// A failure is no result of a test: the wait ends only with a plan that goes through, and the
// task says why it lasts.
func TestWorker_AFailedPlanIsTriedAgain(t *testing.T) {
	for name, c := range map[string]struct {
		fail error
		says string
		said int
	}{
		"GitHub is away": {errors.New("GitHub is away"), "GitHub is away", 2},
		"a bad file":     {errors.Join(testtrain.ErrKinds, errors.New("browser: it names no paths")), "browser: it names no paths", 1},
	} {
		p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
		p.l.fail = c.fail
		var took time.Duration
		p.asked(t, func(env *testsuite.TestWorkflowEnvironment) {
			from := env.Now()
			p.l.during = func() { took = env.Now().Sub(from) }
			env.RegisterDelayedCallback(func() {
				assert.Empty(t, p.l.done, name)
				assert.Empty(t, p.launched, name)
				p.l.fail = nil
			}, 5*time.Hour)
		})
		assert.Equal(t, []int64{1}, p.l.done, name)
		assert.Equal(t, p.l.turns, p.l.ended, "%s: the last turn", name)
		assert.InDelta(t, 5, took.Hours(), 0.5, name)
		// One that is tried again says first that it waits; a file that cannot be used is not.
		require.Len(t, p.d.comments, c.said, "%s: each said once", name)
		last := p.d.comments[c.said-1]
		assert.Contains(t, last, c.says, name)
		assert.Contains(t, last, "tries again", name)
	}
}

// What the failed plan was asked for is not lost when a push asks for another one.
func TestWorker_AFailedPlanIsPartOfTheNext(t *testing.T) {
	env := temporaltest.NewEnv()
	p := newPlanned(&world{})
	p.Register(env)
	var seen []PlanInput
	env.OnActivity(planActivity, mock.Anything, mock.Anything).Return(func(_ context.Context, in PlanInput) (bool, error) {
		seen = append(seen, in)
		if len(in.Fixes) == 1 {
			return false, errors.New("GitHub is away")
		}
		return false, nil
	})
	env.OnActivity(planFailedActivity, mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
	fix := func(repo string) []Fix { return []Fix{{Repo: repo, Commits: []string{shaA}}} }
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(planSignal, PlanInput{Asked: 2, Fixes: fix("acme/site"), OnlyFixes: true}) }, time.Hour)
	env.ExecuteWorkflow(PlanWorkflowName, PlanInput{Asked: 1, Fixes: fix("acme/shop"), OnlyFixes: true})
	require.NoError(t, env.GetWorkflowError())
	assert.Len(t, seen[len(seen)-1].Fixes, 2)
	assert.Equal(t, int64(2), seen[len(seen)-1].Asked)
}

// Its repos name no tests, so nothing waits: as before there were tests.
func TestWorker_AFailedPlanWithoutTests(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"})})
	p.l.named = false
	p.handOver(t)
	assert.Equal(t, []int64{1}, p.l.done)
	assert.Equal(t, p.l.turns, p.l.ended)
	require.Len(t, p.d.comments, 2, "it waits, then it is given up")
	assert.NotContains(t, p.d.comments[1], "tries again")
}

func TestWorker_AClosedTaskWaitsForNoTests(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.l.fail = errors.New("GitHub is away")
	p.closedLater(t)
	assert.Equal(t, []int64{1}, p.l.done)
}

func TestSweep_StartsWhatWasAskedFor(t *testing.T) {
	note := func(n int64, in *PlanInput) testtrain.Want {
		b, err := json.Marshal(in)
		require.NoError(t, err)
		return testtrain.Want{N: n, Input: string(b)}
	}
	fix := func(repo string) []Fix { return []Fix{{Repo: repo, Commits: []string{shaA}}} }
	both, bad, none := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	lost := []testtrain.Plan{
		{TaskID: both, TenantID: "acme", Asked: 4, Wants: []testtrain.Want{note(3, &PlanInput{Person: "bob", Fixes: fix("acme/shop"), OnlyFixes: true}), note(4, &PlanInput{Person: "carol", Fixes: fix("acme/site"), OnlyFixes: true})}},
		{TaskID: bad, TenantID: "acme", Asked: 1, Wants: []testtrain.Want{{N: 1, Input: "{"}}},
		{TaskID: none, TenantID: "acme", Asked: 2, Trains: []testtrain.Train{{OwnerID: "bob"}}},
	}
	away, got := errors.New("Temporal is away"), []PlanInput{}
	s := &Sweeper{Lost: func(context.Context, time.Time) ([]testtrain.Plan, error) { return lost, nil }, Resume: func(_ context.Context, in PlanInput) error {
		got = append(got, in)
		if len(got) == 1 {
			return away
		}
		return nil
	}}
	err := s.Run(t.Context())
	require.ErrorIs(t, err, away)
	require.ErrorContains(t, err, bad.Hex())
	require.Len(t, got, 3, "one that fails holds none of the others")
	assert.Equal(t, PlanInput{TenantID: "acme", TaskID: both.Hex(), Person: "carol", Asked: 4, OnlyFixes: true, Fixes: append(fix("acme/site"), fix("acme/shop")...)}, got[0])
	assert.Equal(t, PlanInput{TenantID: "acme", TaskID: bad.Hex(), Person: "acme", Asked: 1}, got[1])
	assert.Equal(t, PlanInput{TenantID: "acme", TaskID: none.Hex(), Person: "bob", Asked: 2}, got[2])
}

// One that runs may wait for the money of an epic and not know of the note.
func TestSweep_TellsAPlanThatRuns(t *testing.T) {
	flow, in := &mocks.Client{}, PlanInput{TaskID: "7", Asked: 3}
	flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-plan-7", planSignal, in, mock.Anything, PlanWorkflowName, in).Return(nil, nil).Once()
	require.NoError(t, (&Starter{TC: flow}).Resume(t.Context(), in))
	flow.AssertExpectations(t)
}

// The history got too long for one workflow: the next one still owes what this one could not
// plan, also when a push comes before its first step.
func TestWorker_TheNextWorkflowOwesTheFailedPlan(t *testing.T) {
	fix := func(repo string) []Fix { return []Fix{{Repo: repo, Commits: []string{shaA}}} }
	run := func(in PlanInput, fails bool) (env *testsuite.TestWorkflowEnvironment, seen []PlanInput) {
		env = temporaltest.NewEnv()
		newPlanned(&world{}).Register(env)
		env.SetContinueAsNewSuggested(fails)
		env.OnActivity(planActivity, mock.Anything, mock.Anything).Return(func(_ context.Context, in PlanInput) (bool, error) {
			seen = append(seen, in)
			if fails {
				return false, errors.New("GitHub is away")
			}
			return false, nil
		})
		env.OnActivity(planFailedActivity, mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
		if !fails {
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(planSignal, PlanInput{Asked: 2, Fixes: fix("acme/site"), OnlyFixes: true}) }, 0)
		}
		env.ExecuteWorkflow(PlanWorkflowName, in)
		return env, seen
	}
	env, _ := run(PlanInput{Asked: 1, Fixes: fix("acme/shop"), OnlyFixes: true}, true)
	var next *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &next)
	var in PlanInput
	require.NoError(t, converter.GetDefaultDataConverter().FromPayloads(next.Input, &in))
	env, seen := run(in, false)
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, seen, 1)
	assert.Len(t, seen[0].Fixes, 2)
	assert.False(t, seen[0].Unplanned)
}

// The tests are planned, only a review could not be started: nothing waits for tests.
func TestWorker_AReviewThatCannotStartHoldsNoTests(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.l.green[shaA] = true
	p.Launch = func(context.Context, *Record) error { return errors.New("Temporal is away") }
	p.handOver(t)
	require.Len(t, p.d.comments, 2, "it waits, then it is given up")
	assert.NotContains(t, p.d.comments[1], "tries again")
}
