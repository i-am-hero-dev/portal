package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/temporaltest"
)

// No event follows a label that GitHub did not put on: the workflow tries for an hour.
func TestStartCI_GitHubStaysDown(t *testing.T) {
	for name, back := range map[string]int{"for good": 1000, "for half an hour": 10} {
		w := labelWorld(t)
		tries := 0
		env := temporaltest.NewEnv()
		env.SetTestTimeout(time.Minute)
		w.act.Now = env.Now
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
			if tries++; tries < back {
				w.gh.repo.labelDown = errors.New("502")
			}
			return w.act.Run(ctx, in)
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, w.in)
		require.NoError(t, env.GetWorkflowError(), name)
		require.Len(t, w.tasks.comments, 1, name)
		if back == 1000 {
			assert.Contains(t, w.tasks.comments[0], labelWait)
			assert.Empty(t, w.gh.repo.labelled)
			continue
		}
		assert.Contains(t, w.tasks.comments[0], "has not started", "the label got there, this fake runs nothing")
		assert.Len(t, w.gh.repo.labelled, 1)
	}
}

// A pull request that waited for another one has shorter waits, and is told of at the last.
func TestStartCI_GitHubIsDownForAWaitingPullRequest(t *testing.T) {
	env := temporaltest.NewEnv()
	env.SetTestTimeout(time.Minute)
	var last []bool
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
		if in.PR == 7 {
			return Result{Action: ActionMerge, Again: []Input{{PR: 8}}}, nil
		}
		last = append(last, in.LastTry)
		if in.LastTry {
			return Result{Action: ActionBlock}, nil
		}
		return Result{Action: ActionWait, Reason: labelWait}, nil
	}, activityOptions())
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, last, mergeWaitSleeps+1)
	assert.True(t, last[mergeWaitSleeps])
	assert.NotContains(t, last[:mergeWaitSleeps], true)
}

// Whatever a pull request waited for before its label got there, the task is told when no
// run comes. The waits before must not use up the looks for the run.
func TestStartCI_NoRunComesAfterOtherWaits(t *testing.T) {
	for _, waited := range []bool{false, true} { // true: judged after another pull request of the task
		for name, before := range map[string]func(w *world, look int){
			"two failures of GitHub": func(w *world, look int) {
				if look <= 2 {
					w.gh.repo.labelDown = errors.New("502")
				}
			},
			"the lease of a dead look": func(w *world, look int) {
				if look == 1 {
					w.recs.rec.CIAsks = []model.CIAsk{{Repo: "alice/portal", Number: 7, Lease: w.tasks.task.ID, LeaseEnds: w.act.now().Add(ciLease)}}
				}
			},
			"taken off by hand": func(w *world, look int) {
				if look == 3 {
					w.gh.repo.pr.Labels = nil
				}
			},
		} {
			w, looks := labelWorld(t), 0
			env := temporaltest.NewEnv()
			env.SetTestTimeout(time.Minute)
			w.act.Now = env.Now
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
				if in.PR == 1 {
					return Result{Action: ActionMerge, Again: []Input{w.in}}, nil
				}
				looks++
				before(w, looks)
				return w.act.Run(ctx, in)
			}, activityOptions())
			in := w.in
			if waited {
				in.PR = 1
			}
			env.ExecuteWorkflow(WorkflowName, in)
			require.NoError(t, env.GetWorkflowError(), name)
			assert.NotEmpty(t, w.gh.repo.labelled, name)
			require.Len(t, w.tasks.comments, 1, "%s, waited %v", name, waited)
			want := "has not started"
			if name == "taken off by hand" { // it was put on twice
				want = "ci did not start"
			}
			assert.Contains(t, w.tasks.comments[0], want, name)
		}
	}
}

// The label is taken off by hand when the looks for the run are nearly used up, and a look
// is asked for while it is put on again: that run has its full time too.
func TestStartCI_ALookAskedForDuringTheSecondLabel(t *testing.T) {
	w, looks := labelWorld(t), 0
	env := temporaltest.NewEnv()
	env.SetTestTimeout(time.Minute)
	w.act.Now = env.Now
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		if looks++; looks == mergeWaitSleeps {
			w.gh.repo.pr.Labels = nil
		}
		put := len(w.gh.repo.labelled)
		res, err := w.act.Run(ctx, in)
		if put == 1 && len(w.gh.repo.labelled) == 2 {
			env.SignalWorkflow(lookSignal, nil)
		}
		return res, err
	}, activityOptions())
	env.ExecuteWorkflow(WorkflowName, w.in)
	require.NoError(t, env.GetWorkflowError())
	assert.Len(t, w.gh.repo.labelled, 2)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "ci did not start")
}

// A workflow from before these waits looks at them like at any other: four looks, and the
// second pull request that waited is judged without a timer in between.
func TestStartCI_AnOlderWorkflowKeepsItsSteps(t *testing.T) {
	for _, reason := range []string{ciLookWait, ciPutWait, ciStartWait, labelWait} {
		env := temporaltest.NewEnv()
		env.SetTestTimeout(time.Minute)
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.OnGetVersion(startWaitsVersion, workflow.DefaultVersion, workflow.Version(1)).Return(workflow.DefaultVersion)
		looks := map[int]int{}
		env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
			if looks[in.PR]++; in.PR == 7 && looks[7] == waitTries {
				return Result{Action: ActionMerge, Again: []Input{{PR: 8}, {PR: 9}}}, nil
			}
			if looks[in.PR] > waitTries {
				return Result{Action: ActionBlock}, nil
			}
			return Result{Action: ActionWait, Reason: reason}, nil
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
		require.NoError(t, env.GetWorkflowError(), reason)
		assert.Equal(t, map[int]int{7: waitTries, 8: 1, 9: 1}, looks, reason)

		env = temporaltest.NewEnv()
		env.SetTestTimeout(time.Minute)
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.OnGetVersion(startWaitsVersion, workflow.DefaultVersion, workflow.Version(1)).Return(workflow.DefaultVersion)
		n := 0
		env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
			if n++; n > waitTries {
				return Result{Action: ActionBlock}, nil
			}
			return Result{Action: ActionWait, Reason: reason}, nil
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
		require.NoError(t, env.GetWorkflowError(), reason)
		assert.Equal(t, waitTries, n, "it ends as it did: %s", reason)
	}
}
