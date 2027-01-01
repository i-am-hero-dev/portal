package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

var silentBase = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

// silentRun is a hosted review of reviewedSHA that ended at that minute without a verdict.
func silentRun(task bson.ObjectID, minute int, cause string) *model.Run {
	return &model.Run{ID: bson.NewObjectID(), TaskID: task, State: model.RunFailed, CreatedAt: silentBase.Add(time.Duration(minute) * time.Minute),
		CommitReview: &model.CommitReview{SHA: reviewedSHA, Cause: cause}}
}

func TestCommitReviews_AfterTwoSilentEndsEveryPlainStartIsRefused(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	older := silentRun(in.Task.ID, 1, "")
	older.Reason = "its computer was lost"
	st.before = []*model.Run{silentRun(in.Task.ID, 2, "it waited for a person to allow the tool Bash, and nobody answered"), older}
	ctx := tenant.Set(t.Context(), "alice")
	for range 2 {
		err := s.Ready(ctx, in.Task, reviewedSHA)
		require.ErrorContains(t, err, "the tool Bash, and nobody answered. The one before it: its computer was lost.")
		assert.ErrorContains(t, err, "Make a task for the cause")
		assert.ErrorContains(t, err, "again true and a reason")
		assert.ErrorContains(t, s.Start(ctx, in), "gave no verdict")
	}
	assert.Nil(t, st.run)
	require.NoError(t, s.Start(runner.AllowAfterSilence(ctx), in), "a person gave a reason")
	assert.NotNil(t, st.run)
	require.NoError(t, s.Ready(ctx, in.Task, "ffffffffffff"), "another head")
}

func TestCommitReviews_AVerdictOfAnybodyStartsTheCountAnew(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	st.before = []*model.Run{silentRun(in.Task.ID, 9, ""), silentRun(in.Task.ID, 1, "")}
	ctx := tenant.Set(t.Context(), "alice")
	require.Error(t, s.Ready(ctx, in.Task, reviewedSHA))
	d.comments[in.Task.ID] = []*taskmodel.Comment{{AuthorID: "tok#codex-open", CreatedAt: silentBase.Add(5 * time.Minute),
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: reviewedSHA[:8]}}}
	require.NoError(t, s.Ready(ctx, in.Task, reviewedSHA), "one silent run since that verdict")
}

func TestCommitReviewEnds_TellsWhichSilentReviewItIs(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	first, second, third := silentRun(task.ID, 1, ""), silentRun(task.ID, 2, ""), silentRun(task.ID, 3, "")
	verdict := &taskmodel.Comment{CreatedAt: silentBase.Add(150 * time.Second), Review: &taskmodel.Review{SHA: reviewedSHA}}
	for name, c := range map[string]struct {
		ran      *model.Run
		comments []*taskmodel.Comment
		want     string
	}{
		"the first, told after more":    {ran: first, want: "It is the first review of 1a2b3c4d without a verdict. The review is over. A hosted one starts only"},
		"the second":                    {ran: second, want: "It is the second review of 1a2b3c4d without a verdict. The review is over. A hosted one starts only"},
		"the third, past the stop":      {ran: third, want: "It is the third review of 1a2b3c4d"},
		"an older one, told late":       {ran: second, comments: nil, want: "It is the second review"},
		"the first after a verdict":     {ran: third, comments: []*taskmodel.Comment{verdict}, want: "It is the first review of 1a2b3c4d"},
		"one that does not count":       {ran: silentRun(task.ID, 4, ""), want: "gave no verdict: its session ended without one. The review is over. A hosted one starts only"},
		"one before the newest verdict": {ran: first, comments: []*taskmodel.Comment{verdict}, want: "gave no verdict: its session ended without one. The review is over, another one can start."},
	} {
		st, d := newCommitDesk(t), newEndDesk(t, task)
		review := bson.NewObjectID()
		task.ReviewHold = &taskmodel.ReviewHold{ID: review, SHA: reviewedSHA}
		ran := *c.ran
		ran.TenantID, ran.CommitReview = "alice", &model.CommitReview{SHA: reviewedSHA, ReviewID: review}
		st.run, st.before = &ran, []*model.Run{third, second, first}
		s := &CommitReviewEnds{Runs: st.store, Trail: d.trail, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t, c.comments...), Comment: d.comment}
		require.NoError(t, s.RunEnded(t.Context(), "alice", ran.ID), name)
		require.Len(t, d.said, 1, name)
		assert.Contains(t, d.said[0], c.want, name)
	}
}

// The two silent reviews of the old head stay in the history of the task.
func TestCommitReviewEnds_ANewHeadStartsAtTheFirst(t *testing.T) {
	const head = "9f8e7d6c5b4a3f2e1d0c"
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	st, d := newCommitDesk(t), newEndDesk(t, task)
	review := bson.NewObjectID()
	task.ReviewHold = &taskmodel.ReviewHold{ID: review, SHA: head}
	ran := silentRun(task.ID, 3, "")
	ran.TenantID, ran.CommitReview = "alice", &model.CommitReview{SHA: head, ReviewID: review}
	st.run, st.before = ran, []*model.Run{ran, silentRun(task.ID, 2, ""), silentRun(task.ID, 1, "")}
	s := &CommitReviewEnds{Runs: st.store, Trail: d.trail, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t), Comment: d.comment}
	require.NoError(t, s.RunEnded(t.Context(), "alice", ran.ID))
	require.Len(t, d.said, 1)
	assert.Contains(t, d.said[0], "It is the first review of 9f8e7d6c without a verdict. The review is over, another one can start.")
}
