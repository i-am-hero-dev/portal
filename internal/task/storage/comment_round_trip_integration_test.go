//go:build integration

package storage_test

import (
	"reflect"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/filltest"
)

// A new field of a comment fails here until it is listed: should the narrow reads below return
// it? What one of them returns is in the first list, what none does in the second.
const (
	commentFieldsRead    = "ID TaskID AuthorID AuthorName AuthorType Report Review CreatedAt"
	commentFieldsLeftOut = "TenantID Type Body MergedFrom UpdatedAt DeletedAt PublishedAt"
)

// The reads of the release and the move of a merge each name their fields: each is
// compared whole with what was stored, filled in every field.
func (s *CommentStorageSuite) TestReadsAndMove_EveryField() {
	var fields []string
	for _, f := range reflect.VisibleFields(reflect.TypeFor[model.Comment]()) {
		if f.IsExported() {
			fields = append(fields, f.Name)
		}
	}
	s.Require().ElementsMatch(strings.Fields(commentFieldsRead+" "+commentFieldsLeftOut), fields, "list the new field above")
	ctx, taskID := commentCtx("tenant-whole"), bson.NewObjectID()
	full := &model.Comment{}
	filltest.Fill(full)
	full.TenantID, full.TaskID, full.MergedFrom, full.DeletedAt = "tenant-whole", taskID, "", nil
	full.Type, full.Report.State, full.Review.Foreign = model.CommentReport, model.ReportReadyForReview, false
	full.Review.DecidedAt = time.Time{} // it dates the comment, see TestComments_AVerdictStandsAtItsDecision
	s.Require().NoError(s.store.Create(ctx, full))
	stored := s.only(taskID)
	ids := []bson.ObjectID{taskID}

	handOver := &model.Comment{ID: stored.ID, TaskID: taskID, CreatedAt: stored.CreatedAt, Report: &model.Report{Commits: stored.Report.Commits}}
	last, err := s.store.LastHandOver(ctx, taskID)
	s.Require().NoError(err)
	s.Equal(handOver, last)
	handed, err := s.store.HandedOver(ctx, ids)
	s.Require().NoError(err)
	// The reads of many reports also say which state each had.
	named := &model.Report{State: stored.Report.State, Commits: stored.Report.Commits}
	s.Equal([]*model.Comment{{ID: stored.ID, TaskID: taskID, CreatedAt: stored.CreatedAt, Report: named}}, handed)
	handed, err = s.store.HandOvers(ctx, taskID)
	s.Require().NoError(err)
	s.Equal([]*model.Comment{{ID: stored.ID, CreatedAt: stored.CreatedAt, AuthorID: stored.AuthorID, AuthorName: stored.AuthorName,
		AuthorType: stored.AuthorType, Report: named}}, handed)

	r := stored.Review
	verdict := []*model.Comment{{ID: stored.ID, TaskID: taskID, AuthorID: stored.AuthorID, AuthorType: stored.AuthorType, CreatedAt: stored.CreatedAt,
		Review: &model.Review{Verdict: r.Verdict, SHA: r.SHA, ReviewerUnknown: r.ReviewerUnknown, Late: r.Late, TakesBack: r.TakesBack, NoSecondOpinion: r.NoSecondOpinion, About: r.About, Report: r.Report}}}
	got, err := s.store.Verdicts(ctx, ids)
	s.Require().NoError(err)
	s.Equal(verdict, got)
	got, err = s.store.CommitVerdicts(ctx, ids)
	s.Require().NoError(err)
	s.Equal(verdict, got)

	to := bson.NewObjectID()
	n, err := s.store.MoveToTask(ctx, taskID, to, "DEMO-2")
	s.Require().NoError(err)
	s.EqualValues(1, n)
	moved := s.only(to)
	want := *stored
	want.TaskID, want.MergedFrom, want.UpdatedAt = to, "DEMO-2", moved.UpdatedAt
	s.Equal(&want, moved)
}

// only is the one comment of the task.
func (s *CommentStorageSuite) only(taskID bson.ObjectID) *model.Comment {
	all, err := s.store.FindByTaskID(commentCtx("tenant-whole"), taskID)
	s.Require().NoError(err)
	s.Require().Len(all, 1)
	return all[0]
}
