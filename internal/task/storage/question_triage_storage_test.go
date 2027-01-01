//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/utc"
)

// A question in triage is in no list or count and cannot be answered; it is
// counted when it reaches the owner, never when it goes back, and only the
// first result counts.
func (s *TaskStorageSuite) TestQuestionTriage_CountsAndCompareAndSet() {
	ctx := tenantCtx("tenant-qt")
	t := s.newTask("tenant-qt", "QTR-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	old := utc.Now().Add(-time.Hour)
	mk := func(id string) model.Question {
		return model.Question{ID: id, Text: id, AskedAt: old, Triage: &model.QuestionTriage{State: model.TriagePending, At: old}}
	}
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{mk("Q1"), mk("Q2")}, 2, nil))
	count := func() int {
		n, err := s.store.CountOpenQuestions(ctx)
		s.Require().NoError(err)
		return n
	}
	s.Zero(count())
	s.Require().Error(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerOwn, utc.Now(), nil))

	stale, err := s.store.StaleTriages(ctx, utc.Now())
	s.Require().NoError(err)
	s.Len(stale, 2)
	stale, err = s.store.StaleTriages(ctx, old.Add(-time.Minute))
	s.Require().NoError(err)
	s.Empty(stale, "a fresh one is left to its workflow")

	settle := func(qid, state string) bool {
		won, serr := s.store.SettleQuestionTriage(ctx, t.ID, qid, &model.QuestionTriage{State: state, Reason: "r", At: utc.Now()})
		s.Require().NoError(serr)
		return won
	}
	won, err := s.store.SettleQuestionTriage(tenantCtx("tenant-other"), t.ID, "Q1", &model.QuestionTriage{State: model.TriageOwner})
	s.Require().NoError(err)
	s.False(won, "another tenant settles nothing")
	s.True(settle("Q1", model.TriageReturned))
	s.False(settle("Q1", model.TriageOwner))
	s.Zero(count())
	s.Require().Error(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerOwn, utc.Now(), nil))
	s.True(settle("Q2", model.TriageOwner))
	s.False(settle("Q2", model.TriageOwner))
	s.Equal(1, count())
	s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q2", "yes", model.AnswerOwn, utc.Now(), nil))
	s.Zero(count())

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(got.Questions[0].Returned())
	s.Equal("r", got.Questions[0].Triage.Reason)
}

// The sweep reads the one task with a question in triage, not the others.
func (s *TaskStorageSuite) TestPlan_StaleTriages() {
	ctx := tenantCtx("tenant-plan-triage")
	docs := make([]any, 0, 500)
	for i := range 500 {
		t := s.newTask("tenant-plan-triage", fmt.Sprintf("PT-%d", i), bson.NewObjectID())
		t.ID = bson.NewObjectID()
		t.Questions = []model.Question{{ID: "Q1", Text: "a"}}
		docs = append(docs, t)
	}
	docs[7].(*model.Task).Questions[0].Triage = &model.QuestionTriage{State: model.TriagePending}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	ops := s.plans(func() {
		got, serr := s.store.StaleTriages(ctx, utc.Now())
		s.Require().NoError(serr)
		s.Len(got, 1)
	})
	mgtest.RequireIndex(s.T(), ops, "questions.triage.state: 1")
	s.LessOrEqual(ops[0].DocsExamined, int64(1))
}

// A returned question is listed while its task is unfinished; taken, it counts
// as open once, whatever is pressed twice, and leaves the list.
func (s *TaskStorageSuite) TestReturnedQuestions_ListAndTake() {
	ctx, other := tenantCtx("tenant-ret"), tenantCtx("tenant-ret-other")
	returned := &model.QuestionTriage{State: model.TriageReturned, Decision: model.TriageSelf, Reason: "run both", At: utc.Now()}
	add := func(key, status string, tr *model.QuestionTriage) *model.Task {
		t := s.newTask("tenant-ret", key, bson.NewObjectID())
		t.Status = status
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{{ID: "Q1", Text: key, AskedAt: utc.Now(), Triage: tr}}, 1, nil))
		return t
	}
	t := add("RET-1", "todo", returned)
	closed := add("RET-2", "done", returned)
	add("RET-3", "todo", nil)
	keys := func(ctx context.Context) (out []string) {
		got, err := s.store.ListWithReturnedQuestions(ctx)
		s.Require().NoError(err)
		for _, g := range got {
			out = append(out, g.Key)
		}
		return out
	}
	s.Equal([]string{"RET-1"}, keys(ctx))
	s.Empty(keys(other))
	before, err := s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)

	won, err := s.store.TakeReturnedQuestion(other, t.ID, "Q1", utc.Now())
	s.Require().NoError(err)
	s.False(won, "another tenant takes nothing")
	won, err = s.store.TakeReturnedQuestion(ctx, closed.ID, "Q1", utc.Now())
	s.Require().NoError(err)
	s.False(won, "a closed task gets no open question")
	for _, want := range []bool{true, false} {
		won, err = s.store.TakeReturnedQuestion(ctx, t.ID, "Q1", utc.Now())
		s.Require().NoError(err)
		s.Equal(want, won)
	}
	after, err := s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Equal(before+1, after)
	s.Empty(keys(ctx))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("run both", got.Questions[0].Triage.Reason)
	s.NotNil(got.Questions[0].Triage.TakenAt)
	s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerOwn, utc.Now(), nil))
}

// The filtered list reads the tasks that have a returned question, not the others.
func (s *TaskStorageSuite) TestPlan_ReturnedQuestions() {
	ctx := tenantCtx("tenant-plan-ret")
	docs := make([]any, 0, 500)
	for i := range 500 {
		t := s.newTask("tenant-plan-ret", fmt.Sprintf("PR-%d", i), bson.NewObjectID())
		t.ID = bson.NewObjectID()
		t.Questions = []model.Question{{ID: "Q1", Text: "a"}}
		docs = append(docs, t)
	}
	docs[7].(*model.Task).Questions[0].Triage = &model.QuestionTriage{State: model.TriageReturned}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	ops := s.plans(func() {
		got, lerr := s.store.ListWithReturnedQuestions(ctx)
		s.Require().NoError(lerr)
		s.Len(got, 1)
	})
	s.LessOrEqual(ops[0].DocsExamined, int64(1))
}
