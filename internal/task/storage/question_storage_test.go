//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Questions get unique ids from the seq, a second answer is refused, the
// open list and count see only unanswered ones, and a plain task update
// keeps them.
func (s *TaskStorageSuite) TestQuestions_AskAnswerList() {
	ctx := tenantCtx("tenant-q")
	t := s.newTask("tenant-q", "QST-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	other := s.newTask("tenant-q", "QST-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, other))

	qs := []model.Question{{ID: "Q1", Text: "a?", Recommended: "yes", AskedAt: utc.Now()}, {ID: "Q2", Text: "b?", AskedAt: utc.Now()}}
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, qs, 2))
	var de *errx.Error
	s.Require().ErrorAs(s.store.AddQuestions(ctx, t.ID, 0, qs[:1], 1), &de, "a writer that read seq 0 is too late")
	s.Equal(errx.KindConflict, de.Kind())

	n, err := s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Equal(2, n)
	s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerRecommended, utc.Now()))
	s.Require().ErrorAs(s.store.AnswerQuestion(ctx, t.ID, "Q1", "no", model.AnswerOwn, utc.Now()), &de)
	s.Equal(errx.KindConflict, de.Kind(), "an answered question stays answered")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.store.Update(ctx, got), "a plain update keeps the questions")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Questions, 2)
	s.Equal("yes", got.Questions[0].Answer)
	s.True(got.Questions[1].Open())

	list, err := s.store.ListWithOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Require().Len(list, 1, "only the task with an open question")
	s.Equal("QST-1", list[0].Key)
	n, err = s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Equal(1, n)

	n, err = s.store.CountOpenQuestions(tenantCtx("tenant-other"))
	s.Require().NoError(err)
	s.Zero(n, "another tenant sees none")
}
