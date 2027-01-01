//go:build integration

package storage_test

import (
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The answer and its scenario are one write: on the open question and on the list read.
func (s *TaskStorageSuite) TestDecided_StorageConditions() {
	ctx, t := tenantCtx("tenant-dec"), s.newTask("tenant-dec", "DEC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := utc.Now()
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{{ID: "Q1", Text: "a?", AskedAt: now}, {ID: "Q2", Text: "b?", AskedAt: now}}, 2, nil))
	s.Require().NoError(s.store.SetScenarios(ctx, t.ID, 0, []model.Scenario{{ID: "S1", Text: "x"}}, 1, nil))
	write := func(rev int, q string) *model.ScenarioWrite {
		return &model.ScenarioWrite{Rev: rev, Seq: 2, List: []model.Scenario{{ID: "S1", Text: "x"}, {ID: "S2", Tag: model.TagDecided, Question: q}}, Log: []model.ScenarioChange{{ID: "S2", Action: model.ScenarioAdded, Question: q}}}
	}
	var de *errx.Error
	s.Require().ErrorAs(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerOwn, now, write(0, "Q1")), &de, "the list changed since")
	s.Require().Equal(errx.KindConflict, de.Kind())
	chat := []model.Question{{ID: "Q3", Text: "c?", Answer: "yes", AnsweredWith: model.AnswerChat, AnsweredAt: &now}}
	s.Require().ErrorAs(s.store.AddQuestions(ctx, t.ID, 2, chat, 3, write(0, "Q3")), &de)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Questions, 2)
	s.Require().True(got.Questions[0].Open())
	s.Require().Len(got.Scenarios, 1)

	// Two questions answered at once, both from the same read: one of them reads again.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, q := range []string{"Q1", "Q2"} {
		wg.Go(func() { errs[i] = s.store.AnswerQuestion(ctx, t.ID, q, "yes", model.AnswerOwn, now, write(1, q)) })
	}
	wg.Wait()
	s.Require().True((errs[0] == nil) != (errs[1] == nil), "%v", errs)
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Equal(1, got.OpenQuestions())
	s.Require().Equal(2, got.ScenarioRev)
	s.Require().Len(got.ScenarioHistory, 1)
	s.Require().Equal(got.Scenarios[1].Question, got.ScenarioHistory[0].Question)
	s.Require().False(got.Question(got.Scenarios[1].Question).Open())

	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 2, chat, 3, write(2, "Q3")))
}
