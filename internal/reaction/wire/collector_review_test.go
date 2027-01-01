//go:build integration

package wire

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The second review of a task that collects findings keeps its shoulds whole in the review:
// it is an ok, and no task collects them again.
func TestACollectorKeepsItsFindingsInTheReview(t *testing.T) {
	const sha = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	long := strings.Repeat("x", 299) + strings.Repeat(" then retry", 20)[:200]
	require.Len(t, long, 499)
	var points []taskmodel.ReviewPoint
	want := []string{long}
	for i := range 5 {
		want = append(want, "a fault "+strconv.Itoa(i))
	}
	for _, what := range want {
		points = append(points, taskmodel.ReviewPoint{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyNow, What: what})
	}
	r := newFilingRig(t)
	r.reviewed.CreatedBy = &taskmodel.Creator{Type: string(actor.TypeSystem), ID: "review-follow-up"}
	earlier := &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: noon.Add(time.Minute), Type: taskmodel.CommentReview, AuthorID: "alice",
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "read", SHA: sha}}
	files := followup.New(nil, nil, nil, "https://hub.test") // the real one: it touches nothing for a collector
	r.marks.EXPECT().SetReviewFiled(r.mine(), mock.Anything, "", mock.Anything).Return(nil).Once()
	r.says(r.reviewed, earlier)
	r.reads(r.reviewed, 2)
	stored := r.storesComment()

	_, err := (&Checks{Comments: r.comments, Marks: r.marks, Tasks: r.tasks, FollowUps: files, Log: zap.NewNop()}).CreateReview(r.ctx, r.reviewed.ID.Hex(),
		&taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points})

	require.NoError(t, err) // no task key: none was made
	assert.Equal(t, taskmodel.ReviewOK, stored.Review.Verdict)
	var got []string
	for i := range stored.Review.FollowUps {
		got = append(got, stored.Review.FollowUps[i].What)
	}
	assert.ElementsMatch(t, want, got)
}
