//go:build integration

package wire

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// The number of the round is found once, before the verdict is stored. The record and the
// comment have it, on the path of an automatic review and on that of a check run.
func TestTheRoundIsStoredWithTheVerdict(t *testing.T) {
	const a, b, third = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1", "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2", "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	points := func() []taskmodel.ReviewPoint {
		return []taskmodel.ReviewPoint{
			{Severity: taskmodel.SeverityBlocker, Likelihood: taskmodel.LikelyNow, What: "it breaks"},
			{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyTheoretical, Harm: taskmodel.HarmDataLoss, What: "it is lost"},
			{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyNow, What: "it is slow"},
		}
	}
	// twice is a task that was sent back at a and at b, and reports the third commit.
	twice := func() (out []*taskmodel.Comment) {
		for _, sha := range []string{a, b, third} {
			report := reported(sha)
			report.Report.State = taskmodel.ReportReadyForReview
			out = append(out, report)
			if sha != third {
				out = append(out, &taskmodel.Comment{Type: taskmodel.CommentReview, AuthorID: "alice", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "no", Points: points()}})
			}
		}
		for i, c := range out {
			c.ID, c.CreatedAt = bson.NewObjectID(), noon.Add(time.Duration(i)*time.Minute)
		}
		return out
	}
	check := func(r *taskmodel.Review) {
		assert.Equal(t, 3, r.Round)
		assert.Equal(t, taskmodel.ReviewBack, r.Verdict)
		require.Len(t, r.Points, 2, "a blocker, and lost data is one")
		assert.Equal(t, taskmodel.SeverityBlocker, r.Points[1].Severity)
		require.Len(t, r.FollowUps, 1)
		assert.Equal(t, "it is slow", r.FollowUps[0].What)
	}

	r := newFilingRig(t)
	rec := asked(r.reviewed.ID, third)
	r.said.EXPECT().FindByTaskID(r.mine(), r.reviewed.ID).Return(twice(), nil).Times(2) // round, decides
	rec = settle(t, r.stands(), rec, &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points()}, reaction.StateBack)
	check(rec.Verdict)
	r.reads(r.reviewed, 1)
	posted := r.storesComment()
	_, err := r.comments.CreateReview(r.ctx, r.reviewed.ID.Hex(), rec.Verdict) // as the waiter does, and counts nothing
	require.NoError(t, err)
	check(posted.Review)

	// A check run is told, on its lease, the round that its verdict then gets.
	r = newFilingRig(t)
	r.said.EXPECT().FindByTaskID(r.mine(), r.reviewed.ID).Return(twice(), nil).Once()
	told, err := (&Rounds{Comments: r.said}).Of(r.ctx, r.reviewed.ID, bson.NilObjectID)
	require.NoError(t, err)
	assert.Equal(t, 3, told)

	r = newFilingRig(t)
	files, _ := filing(t)
	r.says(r.reviewed, twice()...)
	r.reads(r.reviewed, 2)
	stored := r.storesComment()
	r.marked(stored, 2, nil)
	_, err = (&Checks{Comments: r.comments, Marks: r.marks, Tasks: r.tasks, FollowUps: files, Log: zap.NewNop()}).CreateReview(r.ctx, r.reviewed.ID.Hex(), &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points()})
	require.NoError(t, err)
	check(stored.Review)
}
