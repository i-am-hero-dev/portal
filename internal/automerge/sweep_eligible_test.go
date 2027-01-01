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
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/temporaltest"
)

func (w *sweepWorld) hold() {
	w.recs.rec.PRs[0].Holds = []model.PRHold{{Reason: "wait", At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	w.recs.changed() // saved by somebody else
}

// The workflow of the pull request is in a wait of ten minutes when main moves on. The
// tick five minutes later sees the conflict, and the wait goes on as it was.
func TestWorkflow_ATickDuringALongWait(t *testing.T) {
	for name, long := range map[string]func(w *sweepWorld){
		"for another pull request": func(w *sweepWorld) {
			w.gh.repo.rules.CI.Label = "" // no label: green, and the tier waits
			w.act.Tiers = &fakeTiers{on: true, wait: tasktier.WaitPrefix + ": x"}
		},
		"for the label": func(w *sweepWorld) { w.gh.repo.labelDown = errors.New("502") },
	} {
		w := newSweepWorld(t)
		w.reserves("+a", "-a")
		env, own := temporaltest.NewEnv(), []time.Duration{}
		env.SetTestTimeout(time.Minute)
		w.act.Now = env.Now
		began, moved := env.Now(), time.Duration(0)
		w.tasks.moving = func() { moved = env.Now().Sub(began) }
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
			long(w)
			if !in.Swept {
				own = append(own, env.Now().Sub(began))
			}
			return w.act.Run(ctx, in)
		}, activityOptions())
		both := func(ctx workflow.Context) error {
			swept := w.in
			swept.Swept, swept.Short = true, true
			wait := workflow.ExecuteChildWorkflow(ctx, WorkflowName, w.in)
			if err := workflow.Sleep(ctx, sweepEvery); err != nil {
				return err
			}
			w.gh.repo.pr.MergeableState = "dirty"
			if err := workflow.ExecuteChildWorkflow(ctx, WorkflowName, swept).Get(ctx, nil); err != nil {
				return err
			}
			return wait.Get(ctx, nil)
		}
		env.RegisterWorkflow(both)
		env.ExecuteWorkflow(both)
		require.NoError(t, env.GetWorkflowError(), name)
		assert.Equal(t, sweepEvery, moved.Round(time.Second), name)
		assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves, name)
		assert.Greater(t, own[len(own)-1], 9*time.Minute, "%s: the wait kept its time", name)
		assert.NotContains(t, own, moved, name)
	}
}

func TestWorkflow_ALookBesideAnotherIsShort(t *testing.T) {
	for why, looks := range map[string]int{
		tasktier.WaitPrefix + ": x": 1, tasktier.FileWaitPrefix + ": x": 1, labelWait: 1, ciStartWait: 1, "checks are running": 1, overtakenWait: 1,
		movedWait: 1 + len(soonWaits), mergeWait: 1 + mergeWaitSleeps,
	} {
		env, n := temporaltest.NewEnv(), 0
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
			n++
			return Result{Action: ActionWait, Reason: why}, nil
		}, activityOptions())
		began := env.Now()
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7, Swept: true, Short: true})
		require.NoError(t, env.GetWorkflowError(), why)
		assert.Equal(t, looks, n, why)
		assert.Less(t, env.Now().Sub(began), sweepEvery, why)
	}
}

// Only the sweep looks, and GitHub fails at the label for good: it is said in the end.
func TestWorkflow_ASweptLookSaysWhatStaysBroken(t *testing.T) {
	w, env := newSweepWorld(t), temporaltest.NewEnv()
	env.SetTestTimeout(time.Minute)
	w.act.Now, w.in.Swept = env.Now, true
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		w.gh.repo.labelDown = errors.New("502")
		return w.act.Run(ctx, in)
	}, activityOptions())
	env.ExecuteWorkflow(WorkflowName, w.in)
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], labelWait)
}

// The pull requests that waited for the one of a swept look are judged as swept too.
func TestWorkflow_SweptForTheOthersToo(t *testing.T) {
	for _, swept := range []bool{true, false} {
		env, seen := temporaltest.NewEnv(), []bool{}
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
			seen = append(seen, in.Swept)
			return Result{Action: ActionBlock, Again: []Input{{PR: 8}}}, nil
		}, activityOptions())
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7, Swept: swept})
		require.NoError(t, env.GetWorkflowError())
		assert.Equal(t, []bool{swept, swept}, seen)
	}
}

// The sweep picked the pull request, and at the last read of GitHub it is not one to look
// at any more.
func TestSweep_NotEligibleAnyMore(t *testing.T) {
	for name, change := range map[string]func(w *sweepWorld){
		"a hold on the pull request": (*sweepWorld).hold,
		"the task is on hold":        func(w *sweepWorld) { w.tasks.task.PutOnHold() },
		"the task was moved":         func(w *sweepWorld) { w.tasks.task.Status = taskmodel.StatusInProgress },
		"no ok":                      func(w *sweepWorld) { w.said.list = nil },
		"a back":                     func(w *sweepWorld) { w.said.add(taskmodel.ReviewBack, sha1, codexSession, actor.TypeAgent) },
		"another head":               func(w *sweepWorld) { w.recs.rec.PRs[0].HeadSHA = sha2 },
		"closed":                     func(w *sweepWorld) { w.recs.rec.PRs[0].State = model.PRClosed },
	} {
		for _, dirty := range []bool{true, false} {
			w := newSweepWorld(t)
			r := w.gh.repo
			if r.checks = append(r.checks, ciCheck("build", "failure")); dirty {
				r.pr.MergeableState = "dirty"
			}
			r.reading = func() { r.reading = func() { change(w) } } // before the second read
			w.tick(t)
			assert.Equal(t, 1, w.looks, name)
			assert.Empty(t, w.tasks.moves, "%s, dirty %v", name, dirty)
			assert.Empty(t, w.tasks.comments, "%s, dirty %v", name, dirty)
		}
	}
}

// approving runs then after it said that the head has its ok.
type approving struct {
	Reviews
	then func()
}

func (a *approving) Approved(ctx context.Context, t *taskmodel.Task, repo, sha string) (bool, error) {
	ok, err := a.Reviews.Approved(ctx, t, repo, sha)
	a.then()
	return ok, err
}

func TestSweep_AHoldAtTheWrite(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.pr.MergeableState = "dirty"
	w.act.Reviews = &approving{w.act.Reviews, w.hold}
	w.tick(t)
	assert.Empty(t, w.tasks.moves)
	assert.Empty(t, w.tasks.comments)
	assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), "no verdict that was not told")
}

// The move is done and its comment fails: the next try of the look says it, though the task
// is not in review any more.
func TestSweep_TheCommentIsSaidLater(t *testing.T) {
	w := newSweepWorld(t)
	w.reserves("+a", "ra", "+a")
	w.gh.repo.pr.MergeableState, w.tasks.failNext = "dirty", 1
	require.Error(t, w.sweep.Run(t.Context(), SweepInput{}))
	w.hold()
	w.in.Swept = true
	w.run(t)
	assert.Len(t, w.tasks.moves, 1)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "conflicts with main")
}

func TestSweep_AWebhookNeedsNoOK(t *testing.T) {
	w := newSweepWorld(t)
	w.said.list, w.gh.repo.checks = nil, append(w.gh.repo.checks, ciCheck("build", "failure"))
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
}

// The reviews change while a look finds that the checks do not start.
func TestStartCI_ReviewsChangeBeforeTheEnd(t *testing.T) {
	for _, again := range []bool{false, true} { // the notice, and the end
		for name, change := range map[string]func(w *world, rv *movingReviews){
			"a back": func(_ *world, rv *movingReviews) {
				rv.version, rv.hold = "2", reaction.Hold{Why: "said back", Settled: true}
			},
		} {
			w, rv := labelWorld(t), &movingReviews{}
			w.act.Reviews = rv
			now := w.clock()
			w.run(t)
			*now = now.Add(model.CIStartGrace)
			w.recs.rec.CIAsks[0].Again = again
			r := w.gh.repo
			r.reading = func() { r.reading = func() { change(w, rv) } } // at the read under the lease
			w.run(t)
			assert.Empty(t, w.tasks.blockers, "%s, again %v", name, again)
			assert.Empty(t, w.tasks.moves, "%s, again %v", name, again)
			for _, c := range w.tasks.comments {
				assert.NotContains(t, c, "start", "%s, again %v", name, again)
			}
		}
	}
}
