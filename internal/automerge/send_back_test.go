package automerge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

// What changes between the read of a red check or a conflict and the move of the task.
func TestFail_ChangedBeforeTheMove(t *testing.T) {
	red := func(id int64) Check {
		return Check{ID: id, Name: "e2e", Status: "completed", Conclusion: "failure", AppID: GitHubActionsAppID}
	}
	green := red(1)
	green.Conclusion = "success"
	for name, tc := range map[string]struct {
		dirty  bool
		change func(r *fakeRepo)
		want   Action
	}{
		"nothing":                {false, func(*fakeRepo) {}, ActionFail},
		"another check ended":    {false, func(r *fakeRepo) { r.checks = append(r.checks, ciCheck("lint", "success")) }, ActionFail},
		"a push":                 {false, func(r *fakeRepo) { r.pr.HeadSHA = sha2 }, ActionWait},
		"closed":                 {false, func(r *fakeRepo) { r.pr.Open = false }, ActionWait},
		"the run is green now":   {false, func(r *fakeRepo) { r.checks = []Check{green} }, ActionWait},
		"it runs again":          {false, func(r *fakeRepo) { r.checks = []Check{{ID: 1, Name: "e2e", Status: "in_progress"}} }, ActionWait},
		"a newer run":            {false, func(r *fakeRepo) { r.checks = append(r.checks, red(2)) }, ActionWait},
		"a conflict":             {false, func(r *fakeRepo) { r.pr.MergeableState = "dirty" }, ActionWait},
		"GitHub computes":        {false, func(r *fakeRepo) { r.pr.MergeableState = "unknown" }, ActionWait},
		"a conflict, nothing":    {true, func(*fakeRepo) {}, ActionFail},
		"a conflict, and a push": {true, func(r *fakeRepo) { r.pr.HeadSHA = sha2 }, ActionWait},
		"a conflict that went":   {true, func(r *fakeRepo) { r.pr.MergeableState = "clean" }, ActionWait},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			r := w.gh.repo
			r.checks = []Check{red(1)}
			if tc.dirty {
				r.pr.MergeableState = "dirty"
			}
			r.reading = func() { r.reading = func() { tc.change(r) } } // before the second read
			res := w.run(t)
			assert.Equal(t, tc.want, res.Action)
			if tc.want == ActionWait {
				assert.Equal(t, movedWait, res.Reason)
				assert.Empty(t, w.tasks.moves)
				assert.Empty(t, w.tasks.comments)
				return
			}
			assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
			require.Len(t, w.tasks.comments, 1)
			if !tc.dirty {
				assert.Contains(t, w.tasks.comments[0], "ci red: check e2e failure")
			}
		})
	}
}

// A red check on a head of which GitHub does not know yet whether it conflicts.
func TestFail_AConflictIsKnownLater(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.MergeableState, w.gh.repo.checks = "unknown", []Check{ciCheck("e2e", "failure")}
	assert.Equal(t, Result{Action: ActionWait, Reason: mergeableWait}, w.run(t))
	assert.Empty(t, w.tasks.moves)
	w.gh.repo.pr.MergeableState = "dirty"
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "conflicts with main")
}

func TestFail_TheCommentFailsAfterTheMove(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.reserves("+a", "ra", "+a", "-a")
	w.gh.repo.pr.MergeableState, w.tasks.failNext = "dirty", 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.Len(t, w.tasks.moves, 1)
	for range 2 {
		w.run(t)
	}
	assert.Len(t, w.tasks.moves, 1)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "conflicts with main")
}

// refusedRun is the whole workflow over w while GitHub refuses the merge. then runs after
// each refused look, with its number.
func refusedRun(t *testing.T, w *world, then func(look int)) (res Result, took time.Duration) {
	t.Helper()
	w.gh.repo.mergeErr = fmt.Errorf("%w (Base branch was modified. Review and try the merge again.)", ErrMergeRefused)
	env, looks := temporaltest.NewEnv(), 0
	env.SetTestTimeout(time.Minute)
	w.act.Now = env.Now
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		got, err := w.act.Run(ctx, in)
		looks++
		then(looks)
		return got, err
	}, activityOptions())
	began := env.Now()
	env.ExecuteWorkflow(WorkflowName, w.in)
	require.NoError(t, env.GetWorkflowError())
	require.NoError(t, env.GetWorkflowResult(&res))
	return res, env.Now().Sub(began)
}

func TestWorkflow_ARefusedMergeIsTriedAtOnce(t *testing.T) {
	w, closing := newWorld(t, taskmodel.StatusReview), &looks{}
	w.act.Merged = closing
	res, took := refusedRun(t, w, func(int) { w.gh.repo.mergeErr = nil })
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
	assert.Less(t, took, 5*time.Second)
	assert.Empty(t, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "auto-merged")
	assert.Positive(t, closing.n, "the task may be closed now")
}

func TestWorkflow_AMergeThatStaysRefused(t *testing.T) {
	w, n := newWorld(t, taskmodel.StatusReview), 0
	res, _ := refusedRun(t, w, func(look int) { n = look })
	assert.Equal(t, ActionBlock, res.Action)
	assert.Equal(t, len(soonWaits)+1, n)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "Base branch was modified")
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
}

func TestWorkflow_RefusedThenAConflict(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r *fakeRepo)
		want   Action
		moves  int
	}{
		"a conflict":  {func(r *fakeRepo) { r.pr.MergeableState = "dirty" }, ActionFail, 1},
		"a red check": {func(r *fakeRepo) { r.checks = append(r.checks, ciCheck("e2e", "failure")) }, ActionFail, 1},
		"a push":      {func(r *fakeRepo) { r.pr.HeadSHA, r.mergeErr = sha2, nil }, ActionIgnore, 0},
	} {
		w := newWorld(t, taskmodel.StatusReview)
		res, _ := refusedRun(t, w, func(int) { tc.change(w.gh.repo) })
		assert.Equal(t, tc.want, res.Action, name)
		assert.Len(t, w.tasks.moves, tc.moves, name)
		assert.Empty(t, w.gh.repo.merges, name)
	}
}

// A look that is asked for during a wait gives the short looks back, and they are not the last ones
// for another kind of wait.
func TestWorkflow_TheShortLooksAreGivenBack(t *testing.T) {
	env, last, n := temporaltest.NewEnv(), []bool{}, 0
	env.SetTestTimeout(time.Minute)
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
		n++
		last = append(last, in.LastMerge)
		assert.False(t, in.LastTry, "look %d", n)
		switch {
		case n <= 5:
			return Result{Action: ActionWait, Reason: movedWait}, nil
		case n == 6:
			env.SignalWorkflow(lookSignal, nil)
			return Result{Action: ActionWait, Reason: labelWait}, nil
		case n <= 9:
			return Result{Action: ActionWait, Reason: mergeableWait}, nil
		}
		return Result{Action: ActionBlock}, nil
	}, activityOptions())
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []bool{false, false, false, false, false, true, false, false, false, false}, last)
}

// The same for a signal that comes between two looks, and for one during a look that ends
// with a block.
func TestWorkflow_ASignalBetweenTheLooks(t *testing.T) {
	for name, blocks := range map[string]bool{"in the last wait": false, "during a look that blocks": true} {
		env, last := temporaltest.NewEnv(), []bool{}
		env.SetTestTimeout(time.Minute)
		if !blocks { // the fifth wait is from second 37 to second 77
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(lookSignal, nil) }, 50*time.Second)
		}
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
			last = append(last, in.LastMerge)
			switch n := len(last); {
			case blocks && n == 6:
				env.SignalWorkflow(lookSignal, nil)
				return Result{Action: ActionBlock}, nil
			case n <= 7:
				return Result{Action: ActionWait, Reason: mergeableWait}, nil
			}
			return Result{Action: ActionMerge}, nil
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
		require.NoError(t, env.GetWorkflowError(), name)
		assert.Equal(t, []bool{false, false, false, false, false, blocks, false, false}, last, name)
	}
}

// GitHub computes for longer than the first short looks, and it is merged then.
func TestWorkflow_GitHubStillComputes(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.MergeableState = "unknown"
	res, _ := refusedRun(t, w, func(look int) {
		if w.gh.repo.mergeErr = nil; look == len(soonWaits) {
			w.gh.repo.pr.MergeableState = "clean"
		}
	})
	assert.Equal(t, ActionMerge, res.Action)
}

// The same short looks for a pull request that waited for another one of its task.
func TestWorkflow_RefusedForTheSecondPullRequest(t *testing.T) {
	for name, refusals := range map[string]int{"once": 1, "always": 100} {
		env, seen := temporaltest.NewEnv(), []bool{}
		env.SetTestTimeout(time.Minute)
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
			if in.PR == 7 {
				return Result{Action: ActionMerge, Again: []Input{{PR: 8}}}, nil
			}
			if seen = append(seen, in.LastMerge); len(seen) > 20 {
				return Result{}, errors.New("no end")
			}
			if len(seen) > refusals {
				return Result{Action: ActionMerge}, nil
			}
			return Result{Action: ActionWait, Reason: refusedWait}, nil
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
		require.NoError(t, env.GetWorkflowError(), name)
		if refusals == 1 {
			assert.Equal(t, []bool{false, false}, seen, name)
			continue
		}
		assert.Equal(t, []bool{false, false, false, false, false, true}, seen, name)
	}
}
