package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// mergedNoCommit is unanswered, and GitHub then shows the pull request merged but
// does not name the commit yet. The report still cannot read it.
func mergedNoCommit(t *testing.T) (w *world, ft *fakeTiers, noAnswer GitHub) {
	t.Helper()
	w, ft, _ = unanswered(t, sha1)
	noAnswer = w.act.GitHub
	w.act.GitHub = w.gh
	w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, ""
	w.tasks.task.Status = taskmodel.StatusInProgress
	return w, ft, noAnswer
}

// A look found the merge and is about to say so when a report that cannot read GitHub
// comes: the task is not told that nobody knows whether it is merged.
func TestFinishMerged_WithoutACommitBeforeAReport(t *testing.T) {
	for _, during := range []string{"the move", "the comment"} {
		t.Run(during, func(t *testing.T) {
			w, ft, noAnswer := mergedNoCommit(t)
			ctx := tenant.Set(context.Background(), "u1")
			reported := false
			report := func() {
				reported = true
				w.act.GitHub = noAnswer
				// It read the record before the look began, or it reads it now.
				require.True(t, reportWaits(w.act.sayNoAnswer(ctx, w.in, w.tasks.task, "502")))
				require.True(t, reportWaits(w.act.ReportUnreadable(ctx, w.in, "502")), "the look that finishes it may still fail")
				w.act.GitHub = w.gh
			}
			if during == "the move" {
				w.tasks.moving = report
			} else {
				w.tasks.saying = report
			}
			res, err := w.act.judge(ctx, w.in)
			require.NoError(t, err)
			require.True(t, reported)
			assert.Equal(t, ActionMerge, res.Action)
			assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
			assert.Empty(t, ft.diffs, "no tier is judged by a pull request that is merged")
			assert.Equal(t, model.AutoMergeMerged, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
			pr := w.recs.rec.FindPR("alice/portal", 7)
			require.NotNil(t, pr)
			assert.Equal(t, model.PRMerged, pr.State)
			assert.Empty(t, pr.MergeSHA)
			w.act.GitHub = noAnswer
			require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"), "nothing is left to report")
			assert.Len(t, w.tasks.comments, 1)
		})
	}
}

// The merge is recorded but the comment failed: the next try says it.
func TestFinishMerged_WithoutACommitTheCommentFails(t *testing.T) {
	w, _, _ := mergedNoCommit(t)
	w.reserves("+a", "ra", "+a")
	ctx := tenant.Set(context.Background(), "u1")
	w.tasks.failNext = 1
	_, err := w.act.judge(ctx, w.in)
	require.Error(t, err)
	assert.Equal(t, model.PRMerged, w.recs.rec.FindPR("alice/portal", 7).State)
	res, err := w.act.judge(ctx, w.in)
	require.NoError(t, err)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Len(t, w.tasks.comments, 1)
}

// The event named the commit before the look, which does not know it.
func TestFinishMerged_KeepsTheCommitOfTheEvent(t *testing.T) {
	w, _, _ := mergedNoCommit(t)
	w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, MergeSHA: squashSHA})
	_, err := w.act.judge(tenant.Set(context.Background(), "u1"), w.in)
	require.NoError(t, err)
	assert.Equal(t, squashSHA, w.recs.rec.FindPR("alice/portal", 7).MergeSHA)
	assert.Len(t, w.tasks.comments, 1)
}
