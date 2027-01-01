//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	epicqamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

// One round: two findings wait for their tasks and a third one has a done task. A person saw the
// two. Fewer at the retry closes; the third one opening again, at the retry or before the write,
// refuses with the whole list.
func (s *TaskStorageSuite) TestQAConfirm_WithinOneRound() {
	ctx := tenantCtx(gateTenant)
	shown := []model.QABlocker{{Round: 1, Key: "a"}, {Round: 1, Key: "b"}}
	for name, c := range closes {
		for _, what := range []string{"one cleared", "unseen at the retry", "unseen before the write"} {
			epic := s.epic(ctx, c.from, nil)
			third := s.epic(ctx, model.StatusDone, &epic.ID)
			pending := func(key string) epicqamodel.Filing {
				return epicqamodel.Filing{Key: key, Kind: epicqamodel.KindDefect, State: epicqamodel.FilingPending}
			}
			round := epicqamodel.Round{ID: bson.NewObjectID(), TenantID: gateTenant, EpicID: epic.ID, Number: 1, RunID: bson.NewObjectID(),
				Filings: []epicqamodel.Filing{pending("a"), pending("b"),
					{Key: "c", Kind: epicqamodel.KindDefect, State: epicqamodel.FilingFiled, TaskID: &third.ID}}}
			_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, round)
			s.Require().NoError(err)
			reopen := func() {
				t := s.gateRead(ctx, third.ID)
				t.Status = model.StatusTodo
				s.Require().NoError(s.store.Update(ctx, t))
			}
			between := func() {}
			switch what {
			case "one cleared":
				_, err = s.ses.Collection("epic_qa_rounds").UpdateOne(ctx, bson.M{"_id": round.ID, "filings.key": "b"},
					bson.M{"$set": bson.M{"filings.$.state": epicqamodel.FilingCancelled}})
				s.Require().NoError(err)
			case "unseen at the retry":
				reopen()
			default:
				between = reopen
			}
			skip := 0
			if c.direct && what == "unseen before the write" {
				skip = 1 // past the preflight: the finding comes between the last step's check and its write
			}
			svc, announced := s.closerAfter(skip, between)
			in := confirmed(c.direct, shown...)
			in.CloseWithOpenSubtasks = true

			_, err = svc.Update(ctx, epic.ID.Hex(), in)

			stored := s.gateRead(ctx, epic.ID)
			if what == "one cleared" {
				s.Require().NoError(err, name)
				s.Equal(model.StatusDone, stored.Status, name)
				continue
			}
			var found *task.QAFindingsError
			s.Require().ErrorAs(err, &found, "%s, %s", name, what)
			s.Len(found.Blockers, 3, "%s, %s: the whole list", name, what)
			s.NotEqual(model.StatusDone, stored.Status, "%s, %s", name, what)
			s.NotContains(*announced, "task.completed", "%s, %s", name, what)
			if what == "unseen before the write" { // written, then taken back by the second look
				s.Require().NotEmpty(stored.StatusHistory, name)
				s.Equal(service.ReasonQABlocks, stored.StatusHistory[len(stored.StatusHistory)-1].Reason, name)
			}
		}
	}
}
