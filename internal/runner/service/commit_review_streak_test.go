package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_MoreThanFiftySilentEndsAreCounted(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	for minute := 51; minute > 0; minute-- {
		st.before = append(st.before, silentRun(in.Task.ID, minute, ""))
	}
	require.ErrorContains(t, s.Ready(tenant.Set(t.Context(), "alice"), in.Task, reviewedSHA), "the last 51 hosted runs")
}

// An ok taken back and a verdict whose commit is only on the task end the streak too.
func TestCommitReviews_AVerdictStoredBesideTheCommentStartsTheCountAnew(t *testing.T) {
	for name, say := range map[string]func(task *taskmodel.Task, c *taskmodel.Comment){
		"it takes an ok back": func(_ *taskmodel.Task, c *taskmodel.Comment) { c.Review.TakesBack = reviewedSHA },
		"its commit is only on the task": func(task *taskmodel.Task, c *taskmodel.Comment) {
			task.VerdictCommit = &taskmodel.VerdictCommit{CommentID: c.ID, SHA: reviewedSHA}
		},
	} {
		s, d, st, _, in := commitSetup(t)
		st.before = []*model.Run{silentRun(in.Task.ID, 2, ""), silentRun(in.Task.ID, 1, "")}
		c := &taskmodel.Comment{CreatedAt: silentBase.Add(5 * time.Minute), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}
		say(in.Task, c)
		d.comments[in.Task.ID] = []*taskmodel.Comment{c}
		assert.NoError(t, s.Ready(tenant.Set(t.Context(), "alice"), in.Task, reviewedSHA), name)
	}
}

func TestCommitReviewEnds_TheFiftyFirstSilentReview(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	st, d := newCommitDesk(t), newEndDesk(t, task)
	review := bson.NewObjectID()
	task.ReviewHold = &taskmodel.ReviewHold{ID: review, SHA: reviewedSHA}
	for minute := 51; minute > 0; minute-- {
		st.before = append(st.before, silentRun(task.ID, minute, ""))
	}
	ran := *st.before[0]
	ran.TenantID, ran.CommitReview = "alice", &model.CommitReview{SHA: reviewedSHA, ReviewID: review}
	st.run = &ran
	s := &CommitReviewEnds{Runs: st.store, Trail: d.trail, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t), Comment: d.comment}
	require.NoError(t, s.RunEnded(t.Context(), "alice", ran.ID))
	require.Len(t, d.said, 1)
	assert.Contains(t, d.said[0], "It is review number 51 of 1a2b3c4d")
}

// A verdict with digits that two heads share leaves the streak of the second one.
func TestCommitReviews_SharedDigitsResetNoStreak(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	st.before = []*model.Run{silentRun(in.Task.ID, 2, ""), silentRun(in.Task.ID, 1, "")}
	in.Task.StartedReviews = []taskmodel.StartedReview{{SHA: reviewedSHA[:7] + "fffffffffffffffffffffffffffffffff"}}
	d.comments[in.Task.ID] = []*taskmodel.Comment{{CreatedAt: silentBase.Add(5 * time.Minute),
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: reviewedSHA[:7]}}}
	require.ErrorContains(t, s.Ready(tenant.Set(t.Context(), "alice"), in.Task, reviewedSHA), "gave no verdict")
}
