package automerge

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

// readFailRepo is a repo whose PR cannot be read.
type readFailRepo struct{ *fakeRepo }

func (readFailRepo) PullRequest(context.Context, int) (PRState, error) {
	return PRState{}, errors.New("502")
}

// Only a failed GitHub read is the typed error the workflow reports; a failed
// comment (or save) after a verdict is a plain error.
func TestJudge_OnlyReadFailuresAreTyped(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.gh.repo = &fakeRepo{pr: w.gh.repo.pr, checks: w.gh.repo.checks}
	w.gh.openErr = errors.New("503")
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.True(t, IsUnreadable(err), "a failed open is a read failure")

	w2, _ := tierWorld(t, "db/migrations/0042.sql")
	w2.reserves("+a", "ra")
	w2.tasks.failNext = 1
	_, err = w2.act.Run(context.Background(), w2.in)
	require.Error(t, err)
	assert.False(t, IsUnreadable(err), "a failed comment is not")

	w3, _ := tierWorld(t, "a.go")
	w3.gh.repo = &fakeRepo{pr: w3.gh.repo.pr}
	w3.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w3.gh.repo}}}
	_, err = w3.act.Run(context.Background(), w3.in)
	assert.True(t, IsUnreadable(err), "a failed PR read is one")
}

// A regular look comes every few minutes while GitHub is down.
func TestReportUnreadable_OtherWordsAreNoNews(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.reserves("+a", "-a")
	for _, why := range []string{"github: 502, request 1A", "github: 502, request 2B"} {
		require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, why))
	}
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "request 1A")
}

// The report must not rewrite what happened after the failed read.
func TestReportUnreadable_LeavesAMergeAndANewerHeadAlone(t *testing.T) {
	for name, tc := range map[string]func(w *world){
		"the merge of the head before went through": func(w *world) {
			w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: w.in.Repo, Number: 7, SHA: sha2, Outcome: model.AutoMergeMerging})
			w.gh.repo.pr.Merged, w.gh.repo.pr.Open = true, false
		},
		"merged": func(w *world) {
			w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: w.in.Repo, Number: 7, SHA: sha2, Outcome: model.AutoMergeMerged})
		},
		"github shows it merged": func(w *world) { w.gh.repo.pr.Merged, w.gh.repo.pr.Open = true, false },
		"head moved":             func(w *world) { w.gh.repo.pr.HeadSHA = sha2 },
	} {
		t.Run(name, func(t *testing.T) {
			w, ft := tierWorld(t, "a.go")
			tc(w)
			require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
			assert.Empty(t, w.tasks.comments)
			assert.Empty(t, ft.diffs, "the tier was not rewritten")
			for _, e := range w.recs.rec.AutoMerges {
				assert.NotEqual(t, model.AutoMergeNotMerged, e.Outcome)
			}
		})
	}
}

func unreadableErr() error {
	return temporal.NewApplicationError("read PR: 502", ErrTypeUnreadable)
}

func TestWorkflow_ReportsOnlyAnUnreadablePR(t *testing.T) {
	for name, tc := range map[string]struct {
		err      error
		reported int
	}{
		"read failure":   {unreadableErr(), 1},
		"comment failed": {temporal.NewApplicationError("comment: 502", "X"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
			env.RegisterActivityWithOptions(func(context.Context, Input, string) error { return nil }, activity.RegisterOptions{Name: UnreadableActivity})
			env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(Result{}, tc.err)
			reported := 0
			env.OnActivity(UnreadableActivity, mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, Input, string) error {
				reported++
				return nil
			})
			env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
			require.Error(t, env.GetWorkflowError())
			assert.Equal(t, tc.reported, reported)
		})
	}
}

// One waiting PR failing does not stop the others, and its read failure is
// reported like any other.
func TestWorkflow_AgainContinuesPastAFailure(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	env.RegisterActivityWithOptions(func(context.Context, Input, string) error { return nil }, activity.RegisterOptions{Name: UnreadableActivity})
	var ran, reported []int
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) (Result, error) {
		ran = append(ran, in.PR)
		switch in.PR {
		case 7:
			return Result{Action: ActionMerge, Again: []Input{{PR: 3}, {PR: 4}}}, nil
		case 3:
			return Result{}, unreadableErr()
		}
		return Result{Action: ActionBlock}, nil
	})
	env.OnActivity(UnreadableActivity, mock.Anything, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input, _ string) error {
		reported = append(reported, in.PR)
		return nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.Error(t, env.GetWorkflowError())
	assert.Contains(t, ran, 4, "the PR after the failing one still ran")
	assert.Equal(t, []int{3}, reported)
}

// A late PR opens with no event the waiting workflow sees: it looks again on
// a slow timer, and stops after the bounded number of tries.
func TestWorkflow_TierWaitLooksAgainOnATimer(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	calls := 0
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		if calls < 3 {
			return Result{Action: ActionWait, Reason: tasktier.WaitPrefix + ": other PR"}, nil
		}
		return Result{Action: ActionMerge}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, 3, calls, "the late PR was found on the third look")

	env2 := temporaltest.NewEnv()
	env2.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env2.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	calls = 0
	env2.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		return Result{Action: ActionWait, Reason: tasktier.WaitPrefix + ": other PR"}, nil
	})
	env2.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env2.GetWorkflowError())
	assert.Equal(t, tierWaitSleeps+1, calls, "the first look is at once, the last at the 60th minute")
}

// Three CI waits first, then a tier wait: the tier wait still gets its whole
// hour, so a PR that opens after 30 minutes is found and the last look is at
// the 60th minute.
func TestWorkflow_TierWaitBudgetIsNotUsedUpByCIWaits(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	calls := 0
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		if calls <= 3 {
			return Result{Action: ActionWait, Reason: "checks pending"}, nil
		}
		return Result{Action: ActionWait, Reason: tasktier.WaitPrefix + ": other PR"}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, 3+tierWaitSleeps+1, calls, "3 CI looks, then the tier wait's first look and 6 timed ones")
}

func TestWorkflow_LatePRAfterThirtyMinutesWakesTheTierWait(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	calls := 0
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		calls++
		switch {
		case calls <= 3:
			return Result{Action: ActionWait, Reason: "checks pending"}, nil
		case calls < 3+1+3: // tier looks at 0, 10, 20 minutes: the other PR is not there
			return Result{Action: ActionWait, Reason: tasktier.WaitPrefix + ": other PR"}, nil
		}
		return Result{Action: ActionMerge}, nil // the look at 30 minutes finds it
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	var res Result
	require.NoError(t, env.GetWorkflowResult(&res))
	assert.Equal(t, ActionMerge, res.Action)
}

func (r readFailRepo) PullState(ctx context.Context, number int) (PRState, error) {
	return r.PullRequest(ctx, number)
}
