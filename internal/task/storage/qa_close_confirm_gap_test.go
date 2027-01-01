//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	epicqamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/utc"
)

// A person closes over a gap before its question exists and after it is dropped or agreed
// on, never while it is open, also when it is asked between the check and the write.
func (s *TaskStorageSuite) TestQAConfirm_AGap() {
	ctx := tenantCtx(gateTenant)
	shown := model.QABlocker{Round: 1, Key: "no-limit"}
	agreed := model.Question{ID: "Q1", Gap: "no-limit", Text: "Is there a limit?", Answer: "No.", AnsweredWith: model.AnswerAgreed,
		Positions: []model.Position{{Model: "one"}, {Model: "two"}}}
	now := utc.Now()
	agreed.AnsweredAt = &now
	open := model.Question{ID: "Q1", Gap: "no-limit", Text: "Is there a limit?"}
	dropped := model.Question{ID: "Q1", Gap: "no-limit", Text: "Is there a limit?", Answer: "No longer asked.", AnsweredWith: model.AnswerMoot, AnsweredAt: &now}
	for name, c := range map[string]struct {
		ask            *model.Question
		between, close bool
	}{
		"no question yet": {nil, false, true},
		"open":            {&open, false, false},
		"agreed":          {&agreed, false, true},
		"dropped":         {&dropped, false, true},
		"asked meanwhile": {&open, true, false},
	} {
		epic := s.epic(ctx, model.StatusReview, nil)
		f := epicqamodel.Filing{Key: shown.Key, Kind: epicqamodel.KindGap, State: epicqamodel.FilingPending}
		if c.ask != nil && !c.between {
			f.State, f.EpicID, f.QuestionID = epicqamodel.FilingFiled, &epic.ID, c.ask.ID
		}
		_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, epicqamodel.Round{ID: bson.NewObjectID(), TenantID: gateTenant,
			EpicID: epic.ID, Number: 1, RunID: bson.NewObjectID(), Filings: []epicqamodel.Filing{f}})
		s.Require().NoError(err)
		ask := func() { // a new question counts as a change of the task
			_, err := s.ses.Collection("tasks").UpdateByID(ctx, epic.ID, bson.M{
				"$set": bson.M{"questions": []model.Question{*c.ask}}, "$inc": bson.M{"rev": 1}})
			s.Require().NoError(err)
		}
		if c.ask != nil && !c.between {
			ask()
		}
		var svc *service.TaskService
		svc, _ = s.closer(func() {
			if c.between {
				ask()
			}
		})

		if c.ask != nil && !c.between { // nobody but a person closes over a gap the owner did not answer
			_, err = svc.Update(merger(ctx), epic.ID.Hex(), confirmed(false))
			s.Require().Error(err, name)
			s.Equal(model.StatusReview, s.gateRead(ctx, epic.ID).Status, name)
		}

		_, err = svc.Update(ctx, epic.ID.Hex(), confirmed(false, shown))

		s.Equal(c.close, err == nil, "%s: %v", name, err)
		s.Equal(c.close, s.gateRead(ctx, epic.ID).Status == model.StatusDone, name)
	}
}
