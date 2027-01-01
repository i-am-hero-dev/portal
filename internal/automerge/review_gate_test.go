package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

type fakeReviews struct{ hold reaction.Hold }

func (f *fakeReviews) MergeHold(context.Context, *taskmodel.Task, string, string, bool) (reaction.Hold, error) {
	return f.hold, nil
}

func (f *fakeReviews) Weigh(context.Context, *taskmodel.Task, string, string) error { return nil }

func (f *fakeReviews) Approved(context.Context, *taskmodel.Task, string, string) (bool, error) {
	return f.hold.Why == "", nil
}

func (f *fakeReviews) Version(context.Context, bson.ObjectID) (string, error) { return "", nil }

// A green PR waits in silence while its review runs, and merges after the ok
// with the checks it already has.
func TestReviewGate_MergesAfterTheOKWithoutANewCheck(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	rv := &fakeReviews{reaction.Hold{Why: "the check review of 1a2b3c4d is not done yet"}}
	w.act.Reviews = rv
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.tasks.comments)

	rv.hold = reaction.Hold{}
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Len(t, w.gh.repo.merges, 1)
}

func TestReviewGate_BackBlocksTheHeadAndIsSaidOnce(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.reserves("+a", "-a")
	w.act.Reviews = &fakeReviews{reaction.Hold{Why: "the check review of 1a2b3c4d said back", Settled: true}}
	for range 2 {
		assert.Equal(t, ActionBlock, w.run(t).Action)
	}
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, []string{"PR #7 not merged: the check review of 1a2b3c4d said back"}, w.tasks.comments)
}

// A red check is judged first: a review cannot turn it into a wait.
func TestReviewGate_OnlyHoldsAMerge(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.checks[0].Conclusion = "failure"
	w.act.Reviews = &fakeReviews{reaction.Hold{Why: "is not done yet"}}
	assert.Equal(t, ActionFail, w.run(t).Action)
}
