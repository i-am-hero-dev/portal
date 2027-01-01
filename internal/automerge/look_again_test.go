package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/temporaltest"
)

// PR 7 is blocked and wakes PR 3, which cannot be read and whose report waits.
// The ok of PR 7 comes meanwhile: it is looked at again, whatever became of PR 3.
func TestWorkflow_ALookAskedForWhileAnotherPRFails(t *testing.T) {
	for name, tc := range map[string]struct {
		first  Action
		signal bool
		older  bool // it started before the change
		looks  []int
		tries  int // of the report on PR 3
	}{
		"blocked, and asked for":      {first: ActionBlock, signal: true, looks: []int{7, 3, 7}, tries: 1 + mergeWaitSleeps},
		"blocked, nobody asked":       {first: ActionBlock, looks: []int{7, 3}, tries: 1 + mergeWaitSleeps},
		"merged, nothing is left":     {first: ActionMerge, signal: true, looks: []int{7, 3}, tries: 1 + mergeWaitSleeps},
		"an older one ends as it did": {first: ActionBlock, signal: true, older: true, looks: []int{7, 3}, tries: 1},
	} {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			version := workflow.Version(1)
			if tc.older {
				version = workflow.DefaultVersion
			}
			env.OnGetVersion(lookAgainVersion, workflow.DefaultVersion, workflow.Version(1)).Return(version)
			var looks []int
			env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
				looks = append(looks, in.PR)
				switch {
				case in.PR == 3:
					return Result{}, temporal.NewNonRetryableApplicationError("502", ErrTypeUnreadable, nil)
				case len(looks) > 1:
					return Result{Action: ActionMerge}, nil
				}
				return Result{Action: tc.first, Again: []Input{{PR: 3}}}, nil
			}, activityOptions())
			tries := 0
			env.RegisterActivityWithOptions(func(context.Context, Input, string) error {
				if tries++; tries == 1 && tc.signal {
					env.SignalWorkflow(lookSignal, nil)
				}
				return temporal.NewNonRetryableApplicationError("wait", errTypeReportWaits, nil)
			}, activity.RegisterOptions{Name: UnreadableActivity})
			env.SetTestTimeout(time.Minute)
			env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
			require.True(t, env.IsWorkflowCompleted())
			assert.Equal(t, tc.looks, looks)
			assert.Equal(t, tc.tries, tries)
			require.ErrorContains(t, env.GetWorkflowError(), "PR #3", "nobody else may know of it")
		})
	}
}

// The look at the PR itself fails, and another one is asked for meanwhile. A
// workflow from before the change ends there.
func TestWorkflow_AnOlderOneEndsWithItsOwnFailure(t *testing.T) {
	for version, looks := range map[workflow.Version]int{workflow.DefaultVersion: 1, 1: 2} {
		env := temporaltest.NewEnv()
		env.OnGetVersion(lookAgainVersion, workflow.DefaultVersion, workflow.Version(1)).Return(version)
		n := 0
		env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
			if n++; n > 1 {
				return Result{Action: ActionMerge}, nil
			}
			env.SignalWorkflow(lookSignal, nil)
			return Result{}, temporal.NewNonRetryableApplicationError("no access", "Invented", nil)
		}, activityOptions())
		env.ExecuteWorkflow(Workflow, Input{PR: 7})
		assert.Equal(t, looks, n)
		assert.Equal(t, looks == 2, env.GetWorkflowError() == nil, "a later look replaces the failure")
	}
}
