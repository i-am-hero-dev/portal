package reaction

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// besideOK is OKStands of a commit that has an ok, once have says so.
func besideOK(have *bool) OKStands {
	said := []*taskmodel.Comment{{AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}}}
	return func(_ context.Context, r *Record, rv *taskmodel.Review) error {
		if *have {
			rv.StandsBeside(said, r.SHA, "")
		}
		return nil
	}
}

// decides is ok as the hub's Decides: it files nothing.
func decides(ok OKStands) Decides {
	return func(ctx context.Context, r *Record, rv *taskmodel.Review) (bool, error) { return false, ok(ctx, r, rv) }
}

func aBack(severity string) *taskmodel.Review {
	return &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{{Severity: severity, What: "no test", Likelihood: taskmodel.LikelyNow}}}
}

// A run that was in flight when another review said ok: its verdict is looked at when
// it is posted.
func TestSettle_ARunBesideAnOK(t *testing.T) {
	for severity, want := range map[string]string{taskmodel.SeverityShould: taskmodel.ReviewOK, taskmodel.SeverityBlocker: taskmodel.ReviewBack} {
		d, ok, run := newDesk(tasktier.HoldsBoth), true, bson.NewObjectID()
		d.r.Attempts = []Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}
		var got *taskmodel.Review
		v := &Verdicts{Store: settled(t, d, &got), Wake: func(context.Context, bson.ObjectID) error { return nil }, Log: zap.NewNop(), Decides: decides(besideOK(&ok))}
		require.NoError(t, v.Settle(t.Context(), d.r.ID, run, aBack(severity), 0))
		assert.Equal(t, want, got.Verdict, severity)
		assert.Equal(t, want == taskmodel.ReviewOK, got.Late, severity)
		assert.NotEmpty(t, d.r.Repo)
		assert.Equal(t, d.r.Repo, got.Repo, "later reviews find its points by it")

		d.r.Attempts[0].Problem = "its time was over"
		got = nil
		require.ErrorIs(t, v.Settle(t.Context(), d.r.ID, run, aBack(severity), 0), ErrNotWaiting)
		assert.Nil(t, got)
	}
}

// The ok came between the verdict of the run and the move of the task.
func TestFinish_AnOKBeforeTheMove(t *testing.T) {
	for severity, moves := range map[string]int{taskmodel.SeverityShould: 0, taskmodel.SeverityBlocker: 1} {
		d, ok := newDesk(tasktier.HoldsBoth), true
		d.settle(taskmodel.ReviewBack)
		d.r.Verdict = aBack(severity)
		e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d, OKStands: besideOK(&ok)}
		require.NoError(t, e.Finish(t.Context(), d.r.ID))
		assert.Len(t, d.moves, moves, severity)
		require.Len(t, d.reviews, 1)
		assert.Equal(t, moves == 0, d.reviews[0].Late, severity)
		assert.Equal(t, moves == 0, d.r.State == StateOK, severity)
	}
}

// failsFirst is a task whose first comment is not stored.
type failsFirst struct {
	deskTasks
	failed *bool
}

func (f failsFirst) Review(ctx context.Context, id bson.ObjectID, rv *taskmodel.Review) error {
	if !*f.failed {
		*f.failed = true
		return errors.New("not stored")
	}
	return f.deskTasks.Review(ctx, id, rv)
}

// An ok was saved, then another reviewer's back came before it was posted.
func TestPost_AnOkBecomesLateBesideABack(t *testing.T) {
	should := []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, What: "no test"}}
	for name, saved := range map[string]taskmodel.Review{
		"limited by the round": {Round: taskmodel.BlockerFromRound, FollowUps: should},
		"a back of new cases":  {Round: 1, FollowUps: should, WasBack: true},
	} {
		t.Run(name, func(t *testing.T) {
			saved.Verdict, saved.Summary, saved.SHA = taskmodel.ReviewOK, "read it", shaA
			d := newDesk(tasktier.HoldsBoth)
			d.settle(taskmodel.ReviewOK)
			d.r.Verdict = &saved
			other := []*taskmodel.Comment{{AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: shaA}}}
			leaves := func(_ context.Context, r *Record, rv *taskmodel.Review) error {
				rv.LeavesBack(other, r.SHA, "")
				return nil
			}
			e := &Effects{Records: d, Tasks: failsFirst{deskTasks{d}, new(bool)}, Said: d, Deliveries: d, Merge: d, Owner: d, OKStands: leaves}

			require.Error(t, e.Finish(t.Context(), d.r.ID))
			require.NoError(t, e.Finish(t.Context(), d.r.ID))

			require.Len(t, d.reviews, 1)
			assert.True(t, d.reviews[0].Late)
			assert.True(t, d.r.Verdict.Late, "stored before the comment")
			assert.True(t, d.r.HoldsMerge(), "it holds with the back")
			assert.Zero(t, d.restored)
		})
	}
}
