//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	epicqamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The last subtask closes its parent, an epic without a finding, and not the epic above it,
// which has one: the finding of one epic holds no other.
func (s *TaskStorageSuite) TestQAClose_AutoCompleteStopsAtTheEpicWithAFinding() {
	ctx := tenantCtx(gateTenant)
	upper := s.epic(ctx, model.StatusReview, nil)
	lower := s.epic(ctx, model.StatusReview, &upper.ID)
	leaf := s.epic(ctx, model.StatusReview, &lower.ID)
	s.finding(ctx, upper.ID, 1, "lost-answer")
	svc, _ := s.closer(func() {})
	done := model.StatusDone

	_, err := svc.Update(ctx, leaf.ID.Hex(), &task.UpdateInput{Status: &done})

	s.Require().NoError(err)
	s.Equal(model.StatusDone, s.gateRead(ctx, lower.ID).Status)
	s.Equal(model.StatusReview, s.gateRead(ctx, upper.ID).Status)
}

// An answer of the owner to another question of the epic decides nothing about a gap.
func (s *TaskStorageSuite) TestQAClose_AnotherAnswerDecidesNoGap() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusReview, nil)
	_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, epicqamodel.Round{ID: bson.NewObjectID(), TenantID: gateTenant,
		EpicID: epic.ID, Number: 1, RunID: bson.NewObjectID(), Filings: []epicqamodel.Filing{
			{Key: "no-limit", Kind: epicqamodel.KindGap, State: epicqamodel.FilingFiled, EpicID: &epic.ID, QuestionID: "Q1"}}})
	s.Require().NoError(err)
	now := utc.Now()
	_, err = s.ses.Collection("tasks").UpdateByID(ctx, epic.ID, bson.M{"$set": bson.M{"questions": []model.Question{
		{ID: "Q2", Gap: "other", Text: "Another one?", Answer: "Yes.", AnsweredWith: model.AnswerOwn, AnsweredAt: &now}}}})
	s.Require().NoError(err)
	svc, _ := s.closer(func() {})

	s.False(s.autoClose(ctx, svc, epic.ID))
}
