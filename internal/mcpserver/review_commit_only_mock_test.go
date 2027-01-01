package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// A verdict at a commit of main that is not work of the task, or of a review that was
// started for the release alone, moves nothing: it is a record about that commit.
func TestReviewTask_ACommitOfMainIsJudgedAlone(t *testing.T) {
	for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
		for name, c := range map[string]struct {
			commitOnly bool
			of         delivery.Belongs
			note       string
			about      string
		}{
			"of main, not the task's":            {of: delivery.Belongs{OnMain: true}, note: "of the main branch alone", about: rvSHA},
			"started alone, reported meanwhile":  {commitOnly: true, of: delivery.Belongs{Own: true}, note: "of the main branch alone", about: rvSHA},
			"neither the task's nor one of main": {note: "changes neither the status nor the merge"},
		} {
			t.Run(name+", "+verdict, func(t *testing.T) {
				v := newRVRig(t)
				v.delivery(nil, c.of)
				id := v.held(rvSHA)
				v.work.ReviewHold.CommitOnly = c.commitOnly
				stored := v.stores()
				v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), id).Return(nil).Once() // without a commit
				text := v.serve().must("review_task", v.verdict(id, verdict))
				assert.Contains(t, text, c.note)
				assert.Contains(t, text, `"status":"review"`)
				assert.True(t, stored.review.Foreign)
				assert.Equal(t, c.about, stored.review.About)
			})
		}
	}
}

// The verdict of an ended review for the release alone comes after the reviewer accepted
// the same commit as work of the task: it takes nothing back.
func TestReviewTask_ALateVerdictOfAReviewForTheReleaseAlone(t *testing.T) {
	for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
		t.Run(verdict, func(t *testing.T) {
			v := newRVRig(t)
			v.said = []*taskmodel.Comment{rvOK(v.caller.ID, rvSHA)}
			ended := v.held(rvSHA)
			v.work.StartedReviews = []taskmodel.StartedReview{{ID: v.work.ReviewHold.ID, SHA: rvSHA, CommitOnly: true}}
			v.work.ReviewHold = nil
			stored := v.stores()
			v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), ended).Return(task.ErrReviewNotCurrent).Once()
			text := v.serve().must("review_task", v.verdict(ended, verdict))
			assert.NotContains(t, text, "takes your ok")
			assert.True(t, stored.review.Foreign && stored.review.Late)
			assert.Empty(t, stored.review.SHA+stored.review.About)
		})
	}
}

// start_review takes a commit of main as one for the release alone until it has its
// verdict, and no commit that is neither on main nor the task's.
func TestStartReview_ACommitOfMain(t *testing.T) {
	onMain := delivery.Belongs{OnMain: true}
	t.Run("no verdict yet", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(nil, onMain)
		in := v.starts()
		v.serve().must("start_review", rvStartArgs("Codex", rvCodex))
		assert.True(t, in.CommitOnly)
	})
	t.Run("it has its verdict", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(nil, onMain)
		v.said = []*taskmodel.Comment{{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, About: rvSHA}}}
		assert.Contains(t, v.serve().refused("start_review", rvStartArgs("Codex", rvCodex)), "nothing new to review")
	})
	t.Run("reported after its verdict", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(nil, delivery.Belongs{Own: true, OnMain: true})
		v.said = []*taskmodel.Comment{{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, About: rvSHA}}}
		in := v.starts()
		v.serve().must("start_review", rvStartArgs("Codex", rvCodex))
		assert.False(t, in.CommitOnly)
	})
	t.Run("not on main", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(nil, delivery.Belongs{})
		assert.Contains(t, v.serve().refused("start_review", rvStartArgs("Codex", rvCodex)), "Review the last commit of its own pull request")
	})
}
