package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestReviewsOn(t *testing.T) {
	const (
		one = "abcdef1111111111111111111111111111111111"
		two = "abcdef1222222222222222222222222222222222"
	)
	report := &model.Comment{Report: &model.Report{Commits: []model.CommitRef{{SHA: one}, {SHA: two}}}}
	verdict := func(r model.Review) *model.Comment { return &model.Comment{ID: bson.NewObjectID(), Review: &r} }
	for name, tc := range map[string]struct {
		review model.Review
		last   string // the commit that the task keeps for the verdict
		sha    string
		want   bool
	}{
		"in full":                   {review: model.Review{SHA: one}, sha: one, want: true},
		"other case":                {review: model.Review{SHA: "ABCDEF11"}, sha: one, want: true},
		"digits of one commit":      {review: model.Review{SHA: "abcdef11"}, sha: one, want: true},
		"digits that two share":     {review: model.Review{SHA: "abcdef1"}, sha: one},
		"and not the other either":  {review: model.Review{SHA: "abcdef1"}, sha: two},
		"six digits":                {review: model.Review{SHA: "abcdef"}, sha: one},
		"another commit":            {review: model.Review{SHA: two}, sha: one},
		"asked short, said in full": {review: model.Review{SHA: one}, sha: "abcdef11", want: true},
		"asked ambiguously":         {review: model.Review{SHA: one}, sha: "abcdef1"},
		"taken back":                {review: model.Review{TakesBack: one}, sha: one, want: true},
		"about a commit of main":    {review: model.Review{About: one}, sha: one, want: true},
		"only on the task":          {last: one, sha: one, want: true},
		"no commit at all":          {sha: one},
	} {
		c := verdict(tc.review)
		task := &model.Task{}
		if tc.last != "" {
			task.VerdictCommit = &model.VerdictCommit{CommentID: c.ID, SHA: tc.last}
		}
		got := model.ReviewsOn([]*model.Comment{report, c}, task, tc.sha)
		assert.Equal(t, tc.want, len(got) == 1, name)
	}
	// A head that was never reported is known by the review that was started for it.
	started := &model.Task{StartedReviews: []model.StartedReview{{SHA: two}}}
	short := []*model.Comment{verdict(model.Review{SHA: "abcdef1"})}
	assert.Empty(t, model.ReviewsOn(short, started, one))
}
