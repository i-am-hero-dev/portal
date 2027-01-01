//go:build integration

package storage_test

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	epicqamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/utc"
)

// autoClose tries the automated close of the epic and says whether it went through.
func (s *TaskStorageSuite) autoClose(ctx context.Context, svc *service.TaskService, epic bson.ObjectID) bool {
	s.T().Helper()
	done := model.StatusDone
	_, err := svc.Update(merger(ctx), epic.Hex(), &task.UpdateInput{Status: &done})
	if err != nil {
		var found *task.QAFindingsError
		s.Require().ErrorAs(err, &found)
	}
	return err == nil
}

// A gap waits for the owner: two models that agree do not answer it.
func (s *TaskStorageSuite) TestQAClose_AGapWaitsForTheOwner() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusReview, nil)
	svc, _ := s.closer(func() {})
	f := epicqamodel.Filing{Key: "no-limit", Kind: epicqamodel.KindGap, State: epicqamodel.FilingPending}
	round := bson.NewObjectID()
	_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, epicqamodel.Round{ID: round, TenantID: gateTenant,
		EpicID: epic.ID, Number: 1, RunID: bson.NewObjectID(), Filings: []epicqamodel.Filing{f}})
	s.Require().NoError(err)
	s.False(s.autoClose(ctx, svc, epic.ID), "before the question exists")

	_, err = s.ses.Collection("epic_qa_rounds").UpdateByID(ctx, round, bson.M{"$set": bson.M{
		"filings.0.state": epicqamodel.FilingFiled, "filings.0.epicID": epic.ID, "filings.0.questionID": "Q1"}})
	s.Require().NoError(err)
	ask := func(q model.Question) {
		// Update leaves the questions alone: they have writes of their own.
		_, err := s.ses.Collection("tasks").UpdateByID(ctx, epic.ID, bson.M{"$set": bson.M{"questions": []model.Question{q}}})
		s.Require().NoError(err)
		s.Require().Equal(q.AnsweredWith, s.gateRead(ctx, epic.ID).Questions[0].AnsweredWith)
	}
	q := model.Question{ID: "Q1", Gap: "no-limit", Text: "Is there a limit?"}
	ask(q)
	s.False(s.autoClose(ctx, svc, epic.ID), "while it is open")
	q.Answer, q.AnsweredWith = "No.", model.AnswerAgreed
	q.Positions = []model.Position{{Model: "one"}, {Model: "two"}}
	now := utc.Now()
	q.AnsweredAt = &now
	ask(q)
	s.False(s.autoClose(ctx, svc, epic.ID), "after two models agreed")
	q.Positions, q.AnsweredWith = nil, model.AnswerOwn
	ask(q)
	s.True(s.autoClose(ctx, svc, epic.ID), "after the owner answered")
}

// The task of a defect holds the epic wherever it is, until it is finished or dropped.
func (s *TaskStorageSuite) TestQAClose_ADefectHoldsUntilItsTaskIsOver() {
	ctx := tenantCtx(gateTenant)
	for name, over := range map[string]func(bson.ObjectID){
		"cancelled": func(id bson.ObjectID) {
			t := s.gateRead(ctx, id)
			t.Status = model.StatusCancelled
			s.Require().NoError(s.store.Update(ctx, t))
		},
		"deleted": func(id bson.ObjectID) { s.Require().NoError(s.store.SoftDelete(ctx, id)) },
	} {
		epic := s.epic(ctx, model.StatusReview, nil)
		elsewhere := s.epic(ctx, model.StatusTodo, nil)
		defect := s.epic(ctx, model.StatusTodo, &elsewhere.ID) // moved to another parent
		s.accept(ctx, epic.ID, &defect.ID)
		svc, _ := s.closer(func() {})
		s.False(s.autoClose(ctx, svc, epic.ID), name)
		over(defect.ID)
		s.True(s.autoClose(ctx, svc, epic.ID), name)
	}
}

// A hold put on by hand survives a close that the second look takes back.
func (s *TaskStorageSuite) TestQAClose_AHeldEpicStaysHeld() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusReview, nil)
	held := s.gateRead(ctx, epic.ID)
	held.SetHeldBy(&model.HeldReason{Kind: model.HeldOther, Text: "wait for alice"})
	held.PutOnHold()
	s.Require().NoError(s.store.Update(ctx, held))
	defect := s.epic(ctx, model.StatusDone, &epic.ID)
	s.accept(ctx, epic.ID, &defect.ID)
	svc, _ := s.closer(func() {
		t := s.gateRead(ctx, defect.ID)
		t.Status = model.StatusInProgress
		s.Require().NoError(s.store.Update(ctx, t))
	})

	done := model.StatusDone
	_, err := svc.Update(merger(ctx), epic.ID.Hex(), &task.UpdateInput{Status: &done, CloseWithOpenSubtasks: true})

	s.Require().Error(err)
	stored := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusHold, stored.Status)
	s.Equal(model.StatusInProgress, stored.HeldFrom)
	s.Require().NotNil(stored.HeldBy)
	s.Equal("wait for alice", stored.HeldBy.Text)
}

// The second read fails: the close is taken back, and the epic is held as before.
func (s *TaskStorageSuite) TestQAClose_AHeldEpicStaysHeldWhenTheReadFails() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusReview, nil)
	held := s.gateRead(ctx, epic.ID)
	held.SetHeldBy(&model.HeldReason{Kind: model.HeldOther, Text: "wait for alice"})
	held.PutOnHold()
	s.Require().NoError(s.store.Update(ctx, held))
	svc, _ := s.closer(func() {}, errors.New("the read is lost"))

	done := model.StatusDone
	_, err := svc.Update(merger(ctx), epic.ID.Hex(), &task.UpdateInput{Status: &done})

	s.Require().Error(err)
	stored := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusHold, stored.Status)
	s.Equal(model.StatusInProgress, stored.HeldFrom)
	s.Require().NotNil(stored.HeldBy)
	s.Equal("wait for alice", stored.HeldBy.Text)
}
