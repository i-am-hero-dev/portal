//go:build integration

package storage_test

import (
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func (s *CommentStorageSuite) TestPanelCommentsReadOnlyWhatEachPanelUses() {
	ctx := commentCtx("t1")
	id := bson.NewObjectID()
	body := strings.Repeat("x", 9000)
	now := utc.Now()
	rows := make([]any, 0, 512)
	for range 500 {
		rows = append(rows, model.Comment{TenantID: "t1", TaskID: id, Body: "  preview\n" + body, CreatedAt: now})
	}
	for i := range 6 {
		rows = append(rows, model.Comment{TenantID: "t1", TaskID: id, AuthorType: "agent",
			Type: model.CommentProgress, Body: fmt.Sprintf("note %d\n%s", i, body), CreatedAt: now})
	}
	rows = append(rows,
		model.Comment{TenantID: "t1", TaskID: id, Type: model.CommentReport, Body: body, Report: &model.Report{Summary: "report"}, CreatedAt: now},
		model.Comment{TenantID: "t1", TaskID: id, Type: model.CommentReview, Body: body, Review: &model.Review{Summary: "review"}, CreatedAt: now},
		model.Comment{TenantID: "t1", TaskID: id, Body: "deleted", DeletedAt: &now, CreatedAt: now},
		model.Comment{TenantID: "t2", TaskID: id, Body: "other tenant", CreatedAt: now},
	)
	_, err := s.ses.Collection("task_comments").InsertMany(ctx, rows)
	s.Require().NoError(err)

	legacyCtx, legacyStats := mg.WithOpStats(ctx)
	full, err := s.store.FindByTaskID(legacyCtx, id)
	s.Require().NoError(err)
	activityCtx, activityStats := mg.WithOpStats(ctx)
	activity, err := s.store.FindPanelComments(activityCtx, id, task.ActivityComments)
	s.Require().NoError(err)
	s.Require().Len(activity, 508)
	s.Equal("preview", activity[0].Body)
	s.Equal("report", activity[506].Report.Summary)
	s.Nil(activity[507].Review)
	s.True(activityStats.Ops() <= legacyStats.Ops())
	s.T().Logf("500 long notes: full read %d commands (%s Mongo time), projected activity %d (%s)", legacyStats.Ops(), legacyStats.Time(), activityStats.Ops(), activityStats.Time())
	s.True(len(full[0].Body) > 9000)
	s.True(len(activity[0].Body) < 10)

	notes, err := s.store.FindPanelComments(ctx, id, task.AgentNotes)
	s.Require().NoError(err)
	s.Require().Len(notes, 5)
	s.Equal("note 1", notes[0].Body)
	s.Equal("note 5", notes[4].Body)

	reports, err := s.store.FindPanelComments(ctx, id, task.ReportComments)
	s.Require().NoError(err)
	s.Require().Len(reports, 2)
	s.Equal("report", reports[0].Report.Summary)
	s.Equal("review", reports[1].Review.Summary)
	s.Empty(reports[0].Body)
	s.Empty(reports[1].Body)
}
