//go:build integration

package storage_test

import (
	"fmt"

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
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, qs, 2, nil))
	var de *errx.Error
	s.Require().ErrorAs(s.store.AddQuestions(ctx, t.ID, 0, qs[:1], 1, nil), &de, "a writer that read seq 0 is too late")
	s.Equal(errx.KindConflict, de.Kind())

	n, err := s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Equal(2, n)
	s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerRecommended, utc.Now(), nil))
	s.Require().ErrorAs(s.store.AnswerQuestion(ctx, t.ID, "Q1", "no", model.AnswerOwn, utc.Now(), nil), &de)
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

// Only the store knows whether the task is still cancelled when the answer is written.
func (s *TaskStorageSuite) TestQuestions_MootOfCancelOnlyWhileCancelled() {
	ctx := tenantCtx("tenant-moot")
	t := s.newTask("tenant-moot", "QST-3", bson.NewObjectID())
	t.Status, t.CancelReason = model.StatusCancelled, "duplicate"
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{{ID: "Q1", Text: "a?", AskedAt: utc.Now()}}, 1, nil))
	closes := func(reason string) error {
		return s.store.CloseCancelledQuestion(ctx, t.ID, "Q1", "Task cancelled: "+reason, reason, utc.Now())
	}
	moves := func(status, reason string) {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		got.Status, got.CancelReason = status, reason
		s.Require().NoError(s.store.Update(ctx, got))
	}
	open := func(want int) {
		n, err := s.store.CountOpenQuestions(ctx)
		s.Require().NoError(err)
		s.Equal(want, n)
	}
	moves(model.StatusTodo, "")
	s.Require().Error(closes("duplicate"), "opened again")
	moves(model.StatusCancelled, "too expensive")
	s.Require().Error(closes("duplicate"), "late, of the first cancel")
	open(1)
	s.Require().NoError(closes("too expensive"))
	open(0)
	s.Require().Error(closes("too expensive"), "once")
	s.Require().Error(s.store.AnswerQuestion(ctx, t.ID, "Q1", "yes", model.AnswerOwn, utc.Now(), nil))

	old := s.newTask("tenant-moot", "QST-4", bson.NewObjectID()) // cancelled before a reason was asked for
	old.Status = model.StatusCancelled
	s.Require().NoError(s.store.Create(ctx, old))
	s.Require().NoError(s.store.AddQuestions(ctx, old.ID, 0, []model.Question{{ID: "Q1", Text: "a?", AskedAt: utc.Now()}}, 1, nil))
	s.Require().NoError(s.store.CloseCancelledQuestion(ctx, old.ID, "Q1", "Task cancelled: ", "", utc.Now()))
}

func (s *TaskStorageSuite) TestQuestions_SplitOfferNotWhileCancelled() {
	ctx := tenantCtx("tenant-split")
	for i, status := range []string{model.StatusCancelled, model.StatusDone, model.StatusTodo} {
		t := s.newTask("tenant-split", fmt.Sprintf("QST-%d", 10+i), bson.NewObjectID())
		t.Status = status
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{{ID: "Q1", Text: "Split?", AskedAt: utc.Now()}}, 1, nil))
		err := s.store.CloseSplitOffer(ctx, t.ID, "Q1", "Moot: closed.", utc.Now())
		s.Equal(status == model.StatusCancelled, err != nil, status)
	}
}

// The merge of a pull request ends the open question that asked for it, once; an answer of
// the owner and a cancelled task stay as they are.
func (s *TaskStorageSuite) TestQuestions_EndedByTheirMerge() {
	ctx := tenantCtx("tenant-merge-question")
	pull := &model.PullRef{Repo: "acme/app", Number: 12}
	for i, c := range []struct {
		status   string
		answered bool
		ends     bool
	}{{model.StatusHold, false, true}, {model.StatusReview, true, false}, {model.StatusCancelled, false, false}} {
		t := s.newTask("tenant-merge-question", fmt.Sprintf("QMP-%d", i+1), bson.NewObjectID())
		t.Status = c.status
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{{ID: "Q1", Text: "Merge it?", MergePR: pull, AskedAt: utc.Now()}}, 1, nil))
		if c.answered {
			s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "No, wait.", model.AnswerOwn, utc.Now(), nil))
		}
		s.Equal(c.ends, s.store.CloseMergeQuestion(ctx, t.ID, "Q1", "Merged.", utc.Now()) == nil, c.status)
		s.Require().Error(s.store.CloseMergeQuestion(ctx, t.ID, "Q1", "Merged again.", utc.Now()), c.status)
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		s.Equal(pull, got.Questions[0].MergePR)
		s.Equal(c.ends, got.Questions[0].AnsweredWith == model.AnswerMoot, c.status)
	}
}
