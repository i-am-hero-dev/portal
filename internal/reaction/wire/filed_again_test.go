//go:build integration

package wire

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// claim gives a task to somebody, so that no more findings are written to it.
func claim(tk *taskmodel.Task) {
	tk.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: utc.Now().Add(time.Hour)}
}

// The follow-ups of a check are filed, the record of their task on it fails, and somebody
// claims that task. The sweep finds it again.
func TestChecks_ClaimedAfterAFailedMark(t *testing.T) {
	r, points := newFilingRig(t), longPoints()
	r.says(r.reviewed)
	r.reads(r.reviewed, 2)
	stored := r.storesComment()
	filed := r.filesNew(r.reviewed, 2)
	r.marked(stored, 2, errWrite)
	_, err := r.checks().CreateReview(r.ctx, r.reviewed.ID.Hex(), &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points})
	require.NoError(t, err)
	r.filedOnce(filed, r.reviewed, points)
	require.Empty(t, stored.Review.FollowUpTask, "the record of it failed")
	claim(filed)

	// No update of the claimed task is expected: its description stays.
	r.waiting(stored)
	r.reads(r.reviewed, 1)
	r.finds(filed)
	r.marked(stored, 2, nil)
	require.NoError(t, r.checks().FilePending(t.Context()))
}

// A sweep read what waits before the hub had recorded its filing.
func TestChecks_ASweepWithAnOldList(t *testing.T) {
	r := newFilingRig(t)
	r.redis.SetError("away")
	r.says(r.reviewed)
	r.reads(r.reviewed, 2)
	stored := r.storesComment()
	_, err := r.checks().CreateReview(r.ctx, r.reviewed.ID.Hex(), rarely())
	require.NoError(t, err)
	r.redis.SetError("")
	r.waiting(stored)
	r.reads(r.reviewed, 1)
	filed := r.filesNew(r.reviewed, 2)
	r.marked(stored, 2, nil)
	require.NoError(t, r.checks().FilePending(t.Context()), "the other one files and records it")
	points := []taskmodel.ReviewPoint{{What: "a rare order"}}
	r.filedOnce(filed, r.reviewed, points)
	claim(filed)

	r.waiting(stored) // the old list
	r.reads(r.reviewed, 1)
	r.finds(filed)
	r.marked(stored, 2, nil) // the key stays
	require.NoError(t, r.checks().FilePending(t.Context()))
}

// Two file one verdict at once although the lock should prevent it: the second looked just
// before the first wrote its task. The database refuses the second task, and the next try
// finds the first.
func TestFileVerdict_TheDatabaseRefusesTheSecond(t *testing.T) {
	r := newFilingRig(t)
	points := []taskmodel.ReviewPoint{{What: "a rare order"}}
	filed := r.filesNew(r.reviewed, 2)
	first, err := r.followUps().FileVerdict(r.ctx, r.reviewed, "run1", "", points)
	require.NoError(t, err)
	r.filedOnce(filed, r.reviewed, points)

	r.links.EXPECT().FindByFiledPoints(r.mine(), filed.FiledPoints).Return(nil, nil).Once()
	r.links.EXPECT().FindByLinkKey(r.mine(), linkTo(r.reviewed), task.MaxTasksByLink).Return(nil, nil).Once()
	r.projects.EXPECT().FindByID(r.mine(), r.project.ID).Return(r.project, nil).Once()
	r.store.EXPECT().NextNumber(r.mine(), r.project.ID).Return(3, nil).Once()
	r.store.EXPECT().Create(r.mine(), mock.Anything).Return(errx.Conflict("another task has this review finding already, file the verdict again to find it")).Once()
	_, err = r.followUps().FileVerdict(r.ctx, r.reviewed, "run1", "", points)
	require.ErrorContains(t, err, "has this review finding already")
	r.finds(filed)
	again, err := r.followUps().FileVerdict(r.ctx, r.reviewed, "run1", "", points)
	require.NoError(t, err)
	assert.Equal(t, first, again)
}
