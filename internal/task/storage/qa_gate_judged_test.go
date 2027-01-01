//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// An answer stored between the judgment and the write refuses the write, and the newer epic is
// judged: nothing blocks it any more.
func (s *TaskStorageSuite) TestQAGate_AnotherRevisionIsJudgedAgain() {
	ctx, svc := tenantCtx(gateTenant), s.gate(0)
	epic := s.epic(ctx, model.StatusDone, nil)
	judged := 0

	after, err := svc.MarkQARound(ctx, epic.ID, bson.NewObjectID(), func(ctx context.Context, seen *model.Task) (bool, error) {
		if judged++; judged > 1 {
			return false, nil
		}
		ok, err := s.store.AddGapQuestion(ctx, seen.ID, seen.QuestionSeq, &model.Question{ID: "Q1", Gap: "DEMO-1/gap/S1/a", Text: "Who?"})
		s.True(ok)
		return true, err
	})

	s.Require().NoError(err)
	s.Equal(2, judged)
	s.Equal(model.StatusDone, after.Status)
	s.Empty(s.gateRead(ctx, epic.ID).QAMarks)
}

// A write that is refused after the parent was reopened leaves the parent as it was.
func (s *TaskStorageSuite) TestQAGate_ARefusedMarkCompletesTheParentAgain() {
	ctx, svc := tenantCtx(gateTenant), s.gate(2) // the parent's reopen and its completion
	parent := s.epic(ctx, model.StatusDone, nil)
	epic := s.epic(ctx, model.StatusDone, &parent.ID)
	judged := 0

	_, err := svc.MarkQARound(ctx, epic.ID, bson.NewObjectID(), func(ctx context.Context, seen *model.Task) (bool, error) {
		if judged++; judged > 1 {
			return false, nil
		}
		ok, err := s.store.AddGapQuestion(ctx, seen.ID, seen.QuestionSeq, &model.Question{ID: "Q1", Gap: "DEMO-1/gap/S1/a", Text: "Who?"})
		s.True(ok)
		return true, err
	})

	s.Require().NoError(err)
	s.Equal(model.StatusDone, s.gateRead(ctx, parent.ID).Status)
}
