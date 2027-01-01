package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

// check is one that began and ended some seconds into the run, 0 = not yet.
func check(conclusion string, began, ended int) Check {
	c := Check{Name: "tests", AppID: GitHubActionsAppID, Status: "completed", Conclusion: conclusion}
	at := func(second int) time.Time { return time.Date(2026, 1, 2, 3, 0, second, 0, time.UTC) }
	if began > 0 {
		c.StartedAt = at(began)
	}
	if ended > 0 {
		c.CompletedAt = at(ended)
	}
	if conclusion == "" {
		c.Status = "in_progress"
	}
	return c
}

func TestCancelledChecks(t *testing.T) {
	other := check("success", 101, 130)
	other.AppID = 6
	queued := check("", 0, 0)
	queued.Status = "queued"
	soon, late := 110, 200
	for name, tc := range map[string]struct {
		now    int
		checks []Check
		want   Action
		reason string // part of it
	}{
		"the newer run passed":                 {late, []Check{check("cancelled", 1, 100), check("success", 101, 130)}, ActionMerge, ""},
		"listed the other way round":           {late, []Check{check("success", 101, 130), check("cancelled", 1, 100)}, ActionMerge, ""},
		"the newer run goes on":                {late, []Check{check("cancelled", 1, 100), check("", 101, 0)}, ActionWait, ""},
		"the newer run is queued":              {late, []Check{check("cancelled", 1, 100), queued}, ActionWait, ""},
		"the newer run failed":                 {late, []Check{check("cancelled", 1, 100), check("failure", 101, 130)}, ActionFail, "check tests failure"},
		"cancelled twice, then passed":         {late, []Check{check("cancelled", 1, 50), check("cancelled", 51, 100), check("success", 101, 130)}, ActionMerge, ""},
		"cancelled just now":                   {soon, []Check{check("cancelled", 1, 100)}, ActionWait, cancelWait},
		"no newer run came":                    {late, []Check{check("cancelled", 1, 100)}, ActionFail, "no newer run replaced it"},
		"an older run passed":                  {late, []Check{check("success", 1, 40), check("cancelled", 50, 100)}, ActionFail, "no newer run replaced it"},
		"that of another app says nothing":     {late, []Check{check("cancelled", 1, 100), other}, ActionFail, "no newer run replaced it"},
		"a failed one next to it is told":      {soon, []Check{check("cancelled", 1, 100), {Name: "lint", Status: "completed", Conclusion: "failure"}}, ActionFail, "check lint failure"},
		"a failed one is not replaced by time": {late, []Check{check("failure", 1, 100), check("success", 101, 130)}, ActionFail, "check tests failure"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			w.gh.repo.checks = tc.checks
			w.act.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 0, tc.now, 0, time.UTC) }
			res := w.run(t)
			assert.Equal(t, tc.want, res.Action, res.Reason)
			assert.Contains(t, res.Reason, tc.reason)
			if tc.want == ActionWait {
				assert.Empty(t, w.tasks.comments, "waited for in silence")
				assert.Empty(t, w.tasks.moves)
			}
		})
	}
}

// No event says that no newer run comes, so the workflow looks again by itself, and
// longer than the newer run is waited for.
func TestWorkflow_ACancelledCheckHasItsOwnLooks(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
	began, ended := env.Now(), time.Time{}
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		if ended = env.Now(); ended.Sub(began) <= cancelGrace {
			return Result{Action: ActionWait, Reason: cancelWait}, nil
		}
		return Result{Action: ActionFail}, nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
	require.NoError(t, env.GetWorkflowError())
	assert.Greater(t, ended.Sub(began), cancelGrace)
}

// A conflict is told before the checks: GitHub starts none on such a head.
func TestActivity_AConflictBringsTheTaskBackOnce(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.reserves("+a", "-a")
	w.gh.repo.pr.MergeableState, w.gh.repo.checks = "dirty", nil
	w.run(t)
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "conflicts with main")
	assert.Contains(t, w.tasks.comments[0], "bring the PR branch up to date")
	assert.Equal(t, model.AutoMergeConflict, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
	w.run(t)
	assert.Len(t, w.tasks.comments, 1, "once per head")
}

// The task was sent back or closed by a person while the conflict was read.
func TestActivity_AConflictOverwritesNobody(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.MergeableState = "dirty"
	w.tasks.closing = taskmodel.StatusDone
	w.run(t)
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, taskmodel.StatusDone, w.tasks.task.Status)
}

type looks struct{ n int }

func (l *looks) Look(context.Context, bson.ObjectID) error { l.n++; return nil }

// The merge is in the record and the task was moved, but the comment failed: the
// next try does the rest, and GitHub is asked to merge once.
func TestFinishMerged_ACommentThatFailedIsSaidLater(t *testing.T) {
	w, l := newWorld(t, taskmodel.StatusInProgress), &looks{}
	w.reserves("+a", "ra", "+a")
	w.act.Merged = l
	w.tasks.failNext = 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.Zero(t, l.n)
	res := w.run(t)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Len(t, w.gh.repo.merges, 1)
	assert.Equal(t, []string{taskmodel.StatusReview}, w.tasks.moves)
	assert.Len(t, w.tasks.comments, 1)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
	assert.Equal(t, 1, l.n, "then the task is looked at")
	w.run(t)
	assert.Len(t, w.tasks.comments, 1)
}
