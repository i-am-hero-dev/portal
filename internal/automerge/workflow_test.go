package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

func TestWorkflow_RetriesAWaitThenStops(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		if calls < 3 {
			return Result{Action: ActionWait}, nil
		}
		return Result{Action: ActionMerge}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var res Result
	require.NoError(t, env.GetWorkflowResult(&res))
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, 3, calls)
}

// The setting was read as off, and turned on while the look still went on. Without
// a signal the workflow ends after one look.
func TestWorkflow_TheSettingIsTurnedOnDuringALook(t *testing.T) {
	for name, on := range map[string]bool{"turned on": true, "stays off": false} {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			w := newWorld(t, taskmodel.StatusReview)
			calls := 0
			env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
				calls++
				w.act.Settings = fakeSettings{on: calls > 1}
				res, err := w.act.Run(ctx, in)
				if on && calls == 1 {
					env.SignalWorkflow(lookSignal, nil)
				}
				return res, err
			}, activityOptions())
			env.ExecuteWorkflow(WorkflowName, w.in)
			require.NoError(t, env.GetWorkflowError())
			var res Result
			require.NoError(t, env.GetWorkflowResult(&res))
			if on {
				assert.Equal(t, ActionMerge, res.Action, res.Reason)
				assert.Len(t, w.gh.repo.merges, 1)
				return
			}
			assert.Equal(t, ActionIgnore, res.Action)
			assert.Equal(t, 1, calls)
		})
	}
}

func TestWorkflow_WaitingForeverIsBounded(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		return Result{Action: ActionWait}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, waitTries, calls)
}

func TestStarter_StartsOnlyWhenTheProjectOptedIn(t *testing.T) {
	tc := &mocks.Client{}
	req := delivery.AutoMergeRequest{TenantID: "u1", ProjectID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Repo: "a/b", PR: 7, SHA: sha1}

	off := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return false, nil })
	require.NoError(t, off.Trigger(context.Background(), req))
	tc.AssertNotCalled(t, "ExecuteWorkflow")

	var opts client.StartWorkflowOptions
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, mock.Anything).
		Run(func(a mock.Arguments) { opts = a.Get(1).(client.StartWorkflowOptions) }).Return(nil, nil)
	on := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return true, nil })
	require.NoError(t, on.Trigger(context.Background(), req))
	assert.Equal(t, "automerge-"+req.TaskID.Hex()+"-7-"+sha1, opts.ID, "one workflow per task, PR and head sha")
	assert.Equal(t, enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, opts.WorkflowIDConflictPolicy)
	assert.Equal(t, "q", opts.TaskQueue)
}

// A final verdict wakes the PRs that waited for it, each once; a spent retry
// budget is reported through the unreadable activity.
func TestWorkflow_RunsWaitingPRsAndReportsAnUnreadablePR(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	var ran []int
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) (Result, error) {
		ran = append(ran, in.PR)
		if in.PR == 7 {
			return Result{Action: ActionMerge, Again: []Input{{PR: 3}}}, nil
		}
		return Result{Action: ActionBlock, Again: []Input{{PR: 7}}}, nil // must not loop
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []int{7, 3}, ran)

	env2 := temporaltest.NewEnv()
	env2.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env2.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env2.RegisterActivityWithOptions(func(context.Context, Input, string) error { return nil }, activity.RegisterOptions{Name: UnreadableActivity})
	env2.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(Result{}, temporal.NewNonRetryableApplicationError("502", ErrTypeUnreadable, nil))
	reported := 0
	env2.OnActivity(UnreadableActivity, mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, Input, string) error {
		reported++
		return nil
	})
	env2.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.Error(t, env2.GetWorkflowError())
	assert.Equal(t, 1, reported)
}
