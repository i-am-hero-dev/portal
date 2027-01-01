//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/tenant"
)

// The history of a task is its verdicts and progress reports, the newest first and without
// their bodies; ordinary comments, other tasks and other tenants are not in it.
func (s *CommentStorageSuite) TestFindReviewHistory() {
	comments := storage.NewCommentMongoStorage(s.ses, zap.NewNop()) // with a clock of its own
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	comments.SetTimeFn(func() time.Time { at = at.Add(time.Minute); return at })
	ctx, task := tenant.Set(context.Background(), "history-alice"), bson.NewObjectID()
	add := func(who string, taskID bson.ObjectID, c *model.Comment) {
		c.TenantID, c.TaskID = who, taskID
		s.Require().NoError(comments.Create(tenant.Set(context.Background(), who), c))
	}
	add("history-alice", task, &model.Comment{Report: &model.Report{State: model.ReportReadyForReview, Summary: "built"}, Body: "long"})
	add("history-alice", task, &model.Comment{Body: "a note"})
	add("history-alice", task, &model.Comment{Review: &model.Review{Verdict: model.ReviewBack, Summary: "first"}})
	add("history-alice", bson.NewObjectID(), &model.Comment{Review: &model.Review{Verdict: model.ReviewOK, Summary: "another task"}})
	add("history-bob", task, &model.Comment{Review: &model.Review{Verdict: model.ReviewOK, Summary: "another tenant"}})
	add("history-alice", task, &model.Comment{Review: &model.Review{Verdict: model.ReviewOK, Summary: "second"}})

	got, err := comments.FindReviewHistory(ctx, task, 10)
	s.Require().NoError(err)
	s.Require().Len(got, 3)
	s.Require().Equal([]string{"second", "first"}, []string{got[0].Review.Summary, got[1].Review.Summary})
	s.Require().Equal("built", got[2].Report.Summary)
	s.Require().Empty(got[2].Body)
}
