//go:build integration

package wire

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction/wire/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// longPoints are 20 rare findings that one comment has no room for.
func longPoints() []taskmodel.ReviewPoint {
	out := make([]taskmodel.ReviewPoint, 20)
	for i := range out {
		out[i] = taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelySometimes,
			Where: fmt.Sprintf("shop/price_%02d.go:1", i), What: fmt.Sprintf("finding %02d ", i) + strings.Repeat("w", 400), Fix: fmt.Sprintf("fix %02d ", i) + strings.Repeat("f", 300)}
	}
	return out
}

// A stored verdict keeps every finding whole until its task has it, whatever fails on the
// way and also when the hub that stored it is gone.
func TestChecks_PendingIsFiledLater(t *testing.T) {
	for _, name := range []string{"Redis is away", "the mark after it fails", "the answer of it is lost"} {
		t.Run(name, func(t *testing.T) {
			r, points := newFilingRig(t), longPoints()
			r.says(r.reviewed)
			r.reads(r.reviewed, 2)
			stored := r.storesComment()
			var filed *taskmodel.Task
			if name == "Redis is away" {
				r.redis.SetError("away")
			} else {
				filed = r.filesNew(r.reviewed, 2)
				r.marked(stored, 2, errWrite)
			}
			comment, err := r.checks().CreateReview(r.ctx, r.reviewed.ID.Hex(), &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points, Checked: []string{"checked the change"}})
			require.NoError(t, err, "the verdict is stored")
			require.Contains(t, comment.Body, "read it")
			require.Contains(t, comment.Body, "checked the change")
			require.Contains(t, comment.Body, "finding 00")
			require.Contains(t, comment.Body, "review card")
			expected := taskmodel.Review{FollowUps: points}
			expected.MarkFiled(stored.Review.FollowUpTask)
			assert.Equal(t, expected.FollowUps, stored.Review.FollowUps, "only the comment body is shortened")
			if name != "the answer of it is lost" { // then it was filed and recorded
				assert.Equal(t, points, stored.Review.Unfiled)
				assert.Empty(t, stored.Review.FollowUpTask)
			}

			r.redis.SetError("")
			switch name {
			case "Redis is away":
				r.waiting(stored)
				r.reads(r.reviewed, 1)
				filed = r.filesNew(r.reviewed, 2)
				r.marked(stored, 2, nil)
			case "the mark after it fails":
				r.waiting(stored)
				r.reads(r.reviewed, 1)
				require.NotEmpty(t, filed.FiledPoints)
				r.finds(filed)
				r.marked(stored, 2, nil)
			default: // the mark was stored: the sweep has nothing to read
				r.waiting()
			}
			r.waiting()
			for range 2 { // the second sweep finds nothing to do
				require.NoError(t, r.checks().FilePending(t.Context()))
			}
			r.filedOnce(filed, r.reviewed, points)
			assert.Contains(t, filed.FiledPoints[0], stored.ID.Hex()+"/")
		})
	}
}

// Reviews that wait are filed each for itself: a deleted task has nothing to file, one that
// fails is named, and those after them, also of other people, are filed.
func TestChecks_OneThatFailsHoldsNobodyUp(t *testing.T) {
	r := newFilingRig(t)
	gone, fails, bobs := r.task(2, "Old list"), r.task(3, "Broken list"), r.of("bob")
	r.redis.SetError("away")
	create := func(by *filingRig, about *taskmodel.Task) *taskmodel.Comment {
		by.says(about)
		by.reads(about, 2)
		stored := by.storesComment()
		_, err := by.checks().CreateReview(by.ctx, about.ID.Hex(), rarely())
		require.NoError(t, err)
		return stored
	}
	ofGone, ofFails, ofHers, ofHis := create(r, gone), create(r, fails), create(r, r.reviewed), create(bobs, bobs.reviewed)
	r.redis.SetError("")

	r.waiting(ofGone, ofFails, ofHers, ofHis)
	r.store.EXPECT().FindByID(r.mine(), gone.ID).Return(nil, task.ErrTaskNotFound).Times(2) // in both sweeps
	r.reads(fails, 1)
	r.reads(r.reviewed, 1)
	hers := r.filesNew(r.reviewed, 4)
	r.marked(ofHers, 4, nil)
	bobs.reads(bobs.reviewed, 1)
	his := bobs.filesNew(bobs.reviewed, 2)
	bobs.marked(ofHis, 2, nil)
	c := r.checks()
	broken := mocks.NewFollowUps(t)
	broken.EXPECT().FileVerdict(mock.Anything, mock.MatchedBy(func(tk *taskmodel.Task) bool { return tk.ID == fails.ID }), mock.Anything, mock.Anything, mock.Anything).
		Return("", errors.New("no place for it")).Once()
	broken.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(c.FollowUps.FileVerdict).Times(2)
	c.FollowUps = broken
	require.ErrorContains(t, c.FilePending(t.Context()), "no place for it")
	rare := []taskmodel.ReviewPoint{{What: "a rare order"}}
	r.filedOnce(hers, r.reviewed, rare)
	bobs.filedOnce(his, bobs.reviewed, rare)
	assert.Equal(t, "bob", his.TenantID)

	// No mark is expected for the deleted task: it keeps its points.
	r.waiting(ofGone, ofFails)
	r.reads(fails, 1)
	r.filesNew(fails, 5)
	r.marked(ofFails, 5, nil)
	require.NoError(t, r.checks().FilePending(t.Context()), "the next sweep files the one that failed")
}

// The task was merged into another one before its follow-ups were filed: they are findings
// about the one that has the review now.
func TestChecks_AMergedTaskTakesItsFollowUpsAlong(t *testing.T) {
	r := newFilingRig(t)
	from := r.task(2, "The same list")
	r.redis.SetError("away")
	r.says(from)
	r.reads(from, 2)
	stored := r.storesComment()
	_, err := r.checks().CreateReview(r.ctx, from.ID.Hex(), rarely())
	require.NoError(t, err)
	moved := copyOf(t, stored) // as MoveToTask of the storage leaves it
	moved.TaskID, moved.MergedFrom = r.reviewed.ID, from.Key
	r.redis.SetError("")
	r.waiting(moved)
	r.reads(r.reviewed, 1)
	filed := r.filesNew(r.reviewed, 3)
	r.marked(stored, 3, nil)
	require.NoError(t, r.checks().FilePending(t.Context()))
	r.filedOnce(filed, r.reviewed, []taskmodel.ReviewPoint{{What: "a rare order"}})
}
