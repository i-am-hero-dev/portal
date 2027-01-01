package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func TestStartMerging_AHoldStopsIt(t *testing.T) {
	w := newWorld(t, "review")
	ctx := tenant.Set(context.Background(), "u1")
	task := w.tasks.task
	pr := model.PR{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1}
	pr.AddHold(&model.PRHold{ID: bson.NewObjectID(), Reason: "waits for the owner", At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	rec := recordOf(task)
	rec.PRs = []model.PR{pr}
	require.NoError(t, w.recs.store.Save(ctx, rec))

	entry := &model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging}
	held, err := w.act.startMerging(ctx, task, entry)
	require.NoError(t, err)
	require.NotNil(t, held)
	assert.Equal(t, Decision{Action: ActionBlock, Reason: "on hold: waits for the owner"}, *held)
	saved, err := w.recs.store.Find(ctx, task.ID)
	require.NoError(t, err)
	assert.Nil(t, saved.FindAutoMerge("alice/portal", 7, sha1), "nothing says that a merge started")

	now := saved.PRs[0].Hold().At
	saved.PRs[0].Hold().ClearedAt = &now
	require.NoError(t, w.recs.store.Save(ctx, saved))
	held, err = w.act.startMerging(ctx, task, entry)
	require.NoError(t, err)
	assert.Nil(t, held)
}

// The hold ends while the look that saw it is still saying so.
func TestWorkflow_AHoldThatEndsDuringTheLook(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	looks := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
		if looks++; looks == 1 {
			env.SignalWorkflow(lookSignal, nil)
			return Result{Action: ActionBlock, Reason: "on hold: x"}, nil
		}
		return Result{Action: ActionMerge}, nil
	}, activityOptions())
	env.ExecuteWorkflow(Workflow, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	var res Result
	require.NoError(t, env.GetWorkflowResult(&res))
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, 2, looks)
}
