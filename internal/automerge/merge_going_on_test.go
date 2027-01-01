package automerge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A look read the record before another began to merge, and finds a failed check:
// the task is not moved, nothing is said, and the entry of the merge stays.
func TestSettle_WhileAnotherLookMerges(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	ctx, at := tenant.Set(context.Background(), "u1"), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return at }
	merging := &model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, At: at, Attempt: bson.NewObjectID()}
	_, err := w.act.startMerging(ctx, w.tasks.task, merging)
	require.NoError(t, err)
	for _, found := range []Decision{{Action: ActionFail, Reason: "a check failed"}, {Action: ActionBlock, Reason: "a conflict"},
		{Action: ActionWait, Reason: tasktier.WaitPrefix + " another one"}, {Action: ActionWait, Reason: "checks are running"}} {
		res, serr := w.act.settle(ctx, w.in, w.tasks.task, found)
		require.NoError(t, serr)
		assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, res, found.Reason)
	}
	saved, err := w.act.saveEntry(ctx, w.tasks.task, &model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeWaiting, At: at})
	require.NoError(t, err)
	assert.False(t, saved)
	assert.Empty(t, w.tasks.moves)
	assert.Empty(t, w.tasks.comments)
	assert.Equal(t, merging.Attempt, w.recs.rec.AutoMerges[0].Attempt)
}

// The answer to a merge call is lost and GitHub refuses the calls after it. As
// long as the first may go on the refusal is not said; then it is, once.
func TestWorkflow_RefusedAfterACallWithoutAnAnswer(t *testing.T) {
	refusal := fmt.Errorf("%w (merge already in progress)", ErrMergeRefused)
	for name, tc := range map[string]struct {
		merged bool // GitHub finishes the first call after a while
		again  bool // the pull request is looked at because another one was settled
	}{"it was not merged": {}, "it was not merged, looked at for another one": {again: true}, "it was merged later": {merged: true}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
			env.SetTestTimeout(time.Minute)
			w.act.Now = env.Now
			var began, said time.Time
			calls := 0
			env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
				if in.PR != w.in.PR {
					return Result{Action: ActionMerge, Again: []Input{w.in}}, nil
				}
				switch calls++; {
				case calls == 1:
					began = env.Now()
					w.gh.repo.lost, w.gh.repo.during = errors.New("connection reset"), func() { w.gh.repo.pr = okPR() }
				case calls == 4 && tc.merged:
					w.gh.repo.pr.Merged, w.gh.repo.pr.Open, w.gh.repo.pr.MergeSHA = true, false, squashSHA
				default:
					w.gh.repo.mergeErr = refusal
				}
				res, err := w.act.Run(ctx, in)
				if len(w.tasks.comments) > 0 && said.IsZero() {
					said = env.Now()
				}
				return res, err
			}, activityOptions())
			in := w.in
			if tc.again {
				in.PR = 8
			}
			env.ExecuteWorkflow(Workflow, in)
			require.NoError(t, env.GetWorkflowError())
			require.Len(t, w.tasks.comments, 1)
			if tc.merged {
				assert.Contains(t, w.tasks.comments[0], "auto-merged")
				assert.Equal(t, model.AutoMergeMerged, w.recs.rec.AutoMerges[0].Outcome)
				return
			}
			assert.Contains(t, w.tasks.comments[0], "merge already in progress")
			assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.AutoMerges[0].Outcome)
			assert.GreaterOrEqual(t, said.Sub(began), 2*time.Minute)
		})
	}
}

// Too many looks are merging: a new one does not call GitHub.
func TestMerge_TooManyLooks(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return at }
	rec := recordOf(w.tasks.task)
	for range 20 {
		rec.StartMerging(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, At: at, Attempt: bson.NewObjectID()})
	}
	w.recs.rec.AutoMerges = rec.AutoMerges
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, rec.AutoMerges, w.recs.rec.AutoMerges)
}
