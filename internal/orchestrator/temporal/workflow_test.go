package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

var project = Input{TenantID: "alice", ProjectID: "64b000000000000000000001"}

// run runs the workflow with one answer per look and returns when, from its
// start, it looked.
func run(t *testing.T, answers []Next, during func(env *testsuite.TestWorkflowEnvironment, look int)) (*testsuite.TestWorkflowEnvironment, []time.Duration) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	var looks []time.Duration
	start := env.Now()
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Next, error) {
		assert.Equal(t, project, in)
		looks = append(looks, env.Now().Sub(start).Round(time.Second))
		if during != nil {
			during(env, len(looks))
		}
		return answers[min(len(looks), len(answers))-1], nil
	}, activity.RegisterOptions{Name: ActivityName})
	env.ExecuteWorkflow(WorkflowName, project)
	require.True(t, env.IsWorkflowCompleted())
	return env, looks
}

func TestWorkflow_SignalsOfOneMomentAreOneLook(t *testing.T) {
	env, looks := run(t, []Next{{Wait: time.Hour}, {Wait: time.Hour}, {Over: true}}, func(env *testsuite.TestWorkflowEnvironment, look int) {
		if look == 1 {
			for i := range 5 {
				env.RegisterDelayedCallback(func() { env.SignalWorkflow(Signal, nil) }, time.Minute+time.Duration(i)*time.Millisecond)
			}
		}
	})
	require.NoError(t, env.GetWorkflowError())
	// One look for the first signal, one for those that came while it waited.
	require.Len(t, looks, 3)
	assert.Equal(t, 10*time.Second, looks[0])
	assert.InDelta(t, 80, looks[1].Seconds(), 1)
	assert.InDelta(t, 90, looks[2].Seconds(), 1)
}

func TestWorkflow_LooksWhenTheTimeHasCome(t *testing.T) {
	env, looks := run(t, []Next{{Wait: time.Hour}, {Over: true}}, nil)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []time.Duration{10 * time.Second, time.Hour + 20*time.Second}, looks)
}

func TestWorkflow_ASignalAtTheEndIsNotLost(t *testing.T) {
	env, looks := run(t, []Next{{Over: true}}, func(env *testsuite.TestWorkflowEnvironment, look int) {
		if look == 1 {
			env.SignalWorkflow(Signal, nil)
		}
	})
	require.NoError(t, env.GetWorkflowError())
	assert.Len(t, looks, 2)
}

func TestWorkflow_StartsOverWithAShortHistory(t *testing.T) {
	env, looks := run(t, []Next{{Wait: time.Minute}}, nil)
	assert.True(t, workflow.IsContinueAsNewError(env.GetWorkflowError()))
	assert.Len(t, looks, rounds)
}

// The notices that could not be written go from look to look, also those that a signal
// brought and those at the end of a history.
func TestWorkflow_KeepsTheUnsentNotices(t *testing.T) {
	note := func(kind model.Notice) orchestrator.BudgetNotice {
		return orchestrator.BudgetNotice{Kind: kind, Day: "2026-05-01", At: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC), WorkUSD: 24.5}
	}
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	look := 0
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Next, error) {
		switch look++; look {
		case 1:
			assert.Empty(t, in.Unsent)
			env.SignalWorkflow(Signal, News{Unsent: []orchestrator.BudgetNotice{note(model.NoticeStopped)}})
			return Next{Wait: time.Minute, Unsent: []orchestrator.BudgetNotice{note(model.NoticeNear)}}, nil
		case rounds:
			env.SignalWorkflow(Signal, News{Unsent: []orchestrator.BudgetNotice{note(model.NoticeReviewsNear)}})
		}
		assert.Equal(t, []orchestrator.BudgetNotice{note(model.NoticeNear), note(model.NoticeStopped)}, in.Unsent)
		return Next{Wait: time.Minute, Unsent: in.Unsent}, nil
	}, activity.RegisterOptions{Name: ActivityName})
	env.ExecuteWorkflow(WorkflowName, project)
	var again *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &again)
	var in Input
	require.NoError(t, converter.GetDefaultDataConverter().FromPayloads(again.Input, &in))
	assert.Equal(t, []orchestrator.BudgetNotice{note(model.NoticeNear), note(model.NoticeStopped), note(model.NoticeReviewsNear)}, in.Unsent)
}

type desk struct {
	waits  time.Duration // what the last call had left
	active []model.Settings
	sent   []string
	fails  error
}

func (d *desk) Active(_ context.Context, tenantID string) ([]model.Settings, error) {
	var out []model.Settings
	for i := range d.active {
		if tenantID == "" || d.active[i].TenantID == tenantID {
			out = append(out, d.active[i])
		}
	}
	return out, nil
}

func (d *desk) SignalWithStartWorkflow(ctx context.Context, id, name string, _ any, o client.StartWorkflowOptions, _ any, in ...any) (client.WorkflowRun, error) { //nolint:gocritic // the interface of the Temporal client
	if until, ok := ctx.Deadline(); ok {
		d.waits = time.Until(until)
	}
	d.sent = append(d.sent, in[0].(Input).TenantID+" "+id+" "+name+" "+o.TaskQueue)
	return nil, d.fails
}

func TestNudges(t *testing.T) {
	one, two, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	d := &desk{active: []model.Settings{
		{TenantID: "alice", ProjectID: one, Sessions: []string{"s1"}}, {TenantID: "alice", ProjectID: two, Reviewers: []string{"r1"}}, {TenantID: "bob", ProjectID: other},
	}}
	n := &Nudges{Orchestrators: d, Temporal: d, Queue: "main", Log: zap.NewNop()}
	line := func(tenantID string, id bson.ObjectID) string {
		return tenantID + " orchestrator-wake-" + id.Hex() + " look main"
	}
	sent := func() []string { out := d.sent; d.sent = nil; return out }
	ctx := tenant.Set(context.Background(), "alice")

	pub := n.Publisher(event.NewNoopPublisher(zap.NewNop()))
	publish := func(topic string) {
		e, err := eventmodel.NewEvent(topic, "alice", "test", nil)
		require.NoError(t, err)
		require.NoError(t, pub.Publish(ctx, e))
	}
	publish("task.updated")
	assert.Equal(t, []string{line("alice", one), line("alice", two)}, sent())
	publish(live.ReleaseChangedTopic)
	assert.Len(t, sent(), 2, "a check that failed is told so")
	publish(live.RunChangedTopic)
	publish("project.updated")
	assert.Empty(t, sent())

	n.Session(ctx, "s1")
	assert.Equal(t, []string{line("alice", one)}, sent())
	n.Session(ctx, "r1")
	assert.Equal(t, []string{line("alice", two)}, sent(), "a session that only reviews counts too")
	n.Session(ctx, "s2")
	n.Tenant(ctx, "")
	assert.Empty(t, sent())
	n.Project(ctx, other)
	assert.Len(t, sent(), 1)
	assert.Positive(t, d.waits)
	assert.LessOrEqual(t, d.waits, nudgeTime)
	n.Keep(ctx, other, nil)
	assert.Len(t, sent(), 1)
	assert.Greater(t, d.waits, nudgeTime, "one that was just turned on has nobody else to start it")
	require.NoError(t, n.All(context.Background()))
	assert.Len(t, sent(), 3)

	d.fails = errors.New("temporal is down")
	publish("task.updated") // the change of the task stands
	assert.Len(t, sent(), 2, "one that failed does not stop the others")
	require.Error(t, n.All(context.Background()))
}
