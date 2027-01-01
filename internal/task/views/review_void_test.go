package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

// The card gives the reason of an ok that counts for nothing and how each finding is
// reached, in the newest review and in an earlier one.
func TestReviewCard_SaysWhyAndHowReached(t *testing.T) {
	over := &model.Review{Verdict: model.ReviewOK, Summary: "late", Points: []model.ReviewPoint{{Severity: model.SeverityShould, What: "a", Reached: "press twice"}}}
	over.SetOver()
	older := &model.Review{Verdict: model.ReviewBack, Summary: "first", Points: []model.ReviewPoint{{Severity: model.SeverityShould, What: "b", Reached: "reload"}},
		FollowUps: []model.ReviewPoint{{Severity: model.SeverityShould, What: "c", Reached: "go offline"}}}
	comments := []*model.Comment{{Type: model.CommentReview, AuthorName: "rev", Review: older}, {Type: model.CommentReview, AuthorName: "rev", Review: over}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", comments, Reader{})).Render(context.Background(), &buf))
	for _, want := range []string{"does not count: its review was over", "(reached: press twice)", "(reached: reload)", "(reached: go offline)"} {
		require.Contains(t, buf.String(), want)
	}
}
