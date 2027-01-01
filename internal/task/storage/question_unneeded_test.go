//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Whatever came between the check and the write stays: the close is then a conflict and
// changes neither the question nor the count.
func (s *TaskStorageSuite) TestQuestions_CloseUnneeded() {
	const tenant = "tenant-unneeded"
	ctx := tenantCtx(tenant)
	at := utc.Now().Truncate(time.Millisecond)
	reason := func(by string) *model.SettledAnswer {
		return &model.SettledAnswer{Answer: "PR #12 is merged.", By: by, Positions: []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: by, Model: "Codex"}}}
	}
	n := 0
	fresh := func(triage *model.QuestionTriage) *model.Task {
		n++
		t := s.newTask(tenant, fmt.Sprintf("QUN-%d", n), bson.NewObjectID())
		t.Status = model.StatusReview
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, []model.Question{
			{ID: "Q1", Text: "May I?", OwnerHands: "the yes", Kind: model.KindAccess, AskedAt: at, Triage: triage}, {ID: "Q2", Text: "Blue?", AskedAt: at},
		}, 2, nil))
		return t
	}
	count := func() int {
		c, err := s.store.CountOpenQuestions(ctx)
		s.Require().NoError(err)
		return c
	}
	read := func(t *model.Task) *model.Task {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got
	}

	t := fresh(nil)
	before := count()
	s.Require().NoError(s.store.CloseUnneeded(ctx, t.ID, "Q1", reason("first"), at))
	s.Require().Error(s.store.CloseUnneeded(ctx, t.ID, "Q1", reason("second"), at))
	s.Require().Error(s.store.AnswerQuestion(ctx, t.ID, "Q1", "Yes", model.AnswerOwn, at, nil))
	s.Equal(before-1, count())
	closed := read(t).Questions[0]
	s.Equal([]string{model.AnswerMoot, "PR #12 is merged.", "first", model.KindAccess}, []string{closed.AnsweredWith, closed.Answer, closed.RecordedBy, closed.Kind})
	s.Equal(reason("first").Positions, closed.Positions)
	s.True(at.Equal(*closed.AnsweredAt))
	s.True(read(t).Questions[1].Open(), "the other question stays")

	cancelled := read(t) // a cancel after the close
	cancelled.Status, cancelled.CancelReason = model.StatusCancelled, "duplicate"
	s.Require().NoError(s.store.Update(ctx, cancelled))
	s.Require().Error(s.store.CloseCancelledQuestion(ctx, t.ID, "Q1", "Task cancelled: duplicate", "duplicate", at))
	s.Equal(closed, read(t).Questions[0])

	for name, between := range map[string]func(t *model.Task){
		"the owner answers": func(t *model.Task) {
			s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "Yes", model.AnswerOwn, at, nil))
		},
		"the merge that it waited for": func(t *model.Task) {
			s.Require().NoError(s.store.CloseMergeQuestion(ctx, t.ID, "Q1", "Merged.", at))
		},
		"a cancel whose questions are still open": func(t *model.Task) {
			got := read(t)
			got.Status, got.CancelReason = model.StatusCancelled, "duplicate"
			s.Require().NoError(s.store.Update(ctx, got))
		},
	} {
		t := fresh(nil)
		between(t)
		was, wasOpen := read(t), count()
		s.Require().Error(s.store.CloseUnneeded(ctx, t.ID, "Q1", reason("late"), at), name)
		s.Equal(was, read(t), name)
		s.Equal(wasOpen, count(), name)
	}
	for _, state := range []string{model.TriagePending, model.TriageReturned} {
		t := fresh(&model.QuestionTriage{State: state})
		wasOpen := count()
		s.Require().Error(s.store.CloseUnneeded(ctx, t.ID, "Q1", reason("late"), at), state)
		s.Equal(wasOpen, count(), state)
	}
}
