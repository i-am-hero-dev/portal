//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// Two reports come at once to a task from before it kept the report of its answers.
func (s *TaskStorageSuite) TestAnswersReport_IsNamedOnce() {
	ctx := tenantCtx("tenant-named")
	t := s.newTask("tenant-named", "NAM-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	first := model.AnswersReport{ID: bson.NewObjectID(), At: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)}
	s.Require().NoError(s.store.NameAnswersReport(ctx, t.ID, 0, first))
	s.ErrorIs(s.store.NameAnswersReport(ctx, t.ID, 0, model.AnswersReport{ID: bson.NewObjectID()}), task.ErrAnswersChanged)
	s.ErrorIs(s.store.ReplaceLastAnswers(ctx, t.ID, 0, &model.AnswersStep{}), task.ErrAnswersChanged, "it read the task before")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.AnswersReport)
	s.Equal(first.ID, got.AnswersReport.ID)
	s.Equal(1, got.AnswersRev)
}
