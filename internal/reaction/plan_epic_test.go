package reaction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	taskmodel "iamhero.dev/internal/task/model"
)

// budgetEpics refuses until it is paid, then starts once.
type budgetEpics struct {
	paid           bool
	fail           error
	asked, started int
}

func (b *budgetEpics) Start(_ context.Context, t *taskmodel.Task, _ string) error {
	b.asked++
	switch {
	case b.fail != nil:
		return b.fail
	case t.WorkStatus() != taskmodel.StatusReview:
		return nil
	case !b.paid:
		return &NotNow{Why: "reviews stopped"}
	}
	b.started++
	return nil
}

// planFor runs the plan of a task in review while the steps happen.
func planFor(t *testing.T, b *budgetEpics, steps func(d *desk, env *testsuite.TestWorkflowEnvironment)) time.Duration {
	d, w := newDesk(""), &world{}
	d.status = taskmodel.StatusReview
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.SetTestTimeout(time.Minute)
	k := &Worker{Effects: &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}, Epics: b, Planner: w.planner()}
	k.Codex = &Codex{Records: d, Sessions: d, Room: d, Effects: k.Effects}
	k.Register(env)
	if steps != nil {
		steps(d, env)
	}
	from := env.Now()
	env.ExecuteWorkflow(PlanWorkflowName, PlanInput{TenantID: "alice", TaskID: d.r.TaskID.Hex(), Person: "bob"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	return env.Now().Sub(from)
}

// The review of an epic is asked for once: at the limit of the day it waits, and
// starts once when there is money again.
func TestPlanWorkflow_TheEpicWaitsForTheBudget(t *testing.T) {
	b := &budgetEpics{}
	took := planFor(t, b, func(_ *desk, env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { b.paid = true }, 9*time.Hour)
	})
	assert.Equal(t, 1, b.started)
	assert.InDelta(t, 9, took.Hours(), 0.4)

	paid := &budgetEpics{paid: true}
	assert.Less(t, planFor(t, paid, nil), time.Minute)
	assert.Equal(t, 1, paid.asked, "nothing waits when it could start")

	left := &budgetEpics{}
	took = planFor(t, left, func(d *desk, env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { d.status = taskmodel.StatusInProgress }, time.Hour)
	})
	assert.Zero(t, left.started)
	assert.Less(t, took, 2*time.Hour, "it left review")

	again := &budgetEpics{}
	planFor(t, again, func(d *desk, env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() {
			again.paid = true
			env.SignalWorkflow(planSignal, PlanInput{TenantID: "alice", TaskID: d.r.TaskID.Hex(), Person: "carol"})
		}, 5*time.Minute)
	})
	assert.Equal(t, 1, again.started, "a new hand-over does not wait for the next look")

	broken := &budgetEpics{fail: errors.New("the database is down")}
	planFor(t, broken, func(_ *desk, env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { broken.fail, broken.paid = nil, true }, 3*time.Hour)
	})
	assert.Equal(t, 1, broken.started)
}

// A plan activity from before the update returned no value: nothing waits.
func TestPlanWorkflow_AnOldResult(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(context.Context, PlanInput) error { return nil }, activity.RegisterOptions{Name: planActivity})
	env.ExecuteWorkflow(PlanWorkflow, PlanInput{TenantID: "alice"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}
