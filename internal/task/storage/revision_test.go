//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
)

// TestRev_EveryWriterStopsASaveInFlight: a save that read the task before
// another write is refused, whoever wrote and also when the clock stood still.
func (s *TaskStorageSuite) TestRev_EveryWriterStopsASaveInFlight() {
	const tenantID, person = "tenant-rev", "carol"
	ctx := tenantCtx(tenantID)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := storage.NewMongoStorage(s.ses, zap.NewNop())
	store.SetTimeFn(func() time.Time { return now })
	tasks := s.ses.Collection(contexts.TasksCollection)
	const url, checked = "https://example.com/doc", "task:old"
	log := model.LinkChange{Label: "x"}

	writers := map[string]func(id bson.ObjectID) error{
		"add link": func(id bson.ObjectID) error {
			return store.AddLink(ctx, id, model.Link{URL: "https://example.com/new"}, log)
		},
		"replace link": func(id bson.ObjectID) error { return store.AddLink(ctx, id, model.Link{URL: url, Title: "new"}, log) },
		"remove link":  func(id bson.ObjectID) error { return store.RemoveLink(ctx, id, url, log) },
		"confirm link": func(id bson.ObjectID) error { return store.ConfirmLink(ctx, id, url, person) },
		"move check": func(id bson.ObjectID) error {
			_, err := store.MoveCheck(ctx, id, checked, model.Link{URL: "A-2", Key: "task:new"}, []model.LinkChange{log})
			return err
		},
		"drop check": func(id bson.ObjectID) error { return store.DropCheck(ctx, id, checked, log) },
		"set tag":    func(id bson.ObjectID) error { return store.SetTag(ctx, id, model.TagPair{Key: "desk"}, person, "") },
		"remove tag": func(id bson.ObjectID) error { return store.RemoveTag(ctx, id, model.TagPair{Key: "home"}, person, "") },
		"unassign": func(id bson.ObjectID) error {
			_, err := store.Unassign(ctx, id, person)
			return err
		},
		"merge contexts": func(bson.ObjectID) error {
			_, err := contexts.Retag(ctx, tasks, s.ses.Collection(contexts.Collection), tenantID, "home", &model.TagPair{Key: "house"})
			return err
		},
		"drop context": func(bson.ObjectID) error {
			_, err := contexts.Retag(ctx, tasks, s.ses.Collection(contexts.Collection), tenantID, "home", nil)
			return err
		},
		"ask": func(id bson.ObjectID) error {
			return store.AddQuestions(ctx, id, 3, []model.Question{{ID: "Q4", Text: "Which color?"}}, 4, nil)
		},
		"answer": func(id bson.ObjectID) error { return store.AnswerQuestion(ctx, id, "Q1", "Blue", "", now, nil) },
		"take returned question": func(id bson.ObjectID) error {
			_, err := store.TakeReturnedQuestion(ctx, id, "Q2", now)
			return err
		},
		"question to the owner": func(id bson.ObjectID) error {
			_, err := store.SettleQuestionTriage(ctx, id, "Q3", &model.QuestionTriage{State: model.TriageOwner})
			return err
		},
		"question returned": func(id bson.ObjectID) error {
			_, err := store.SettleQuestionTriage(ctx, id, "Q3", &model.QuestionTriage{State: model.TriageReturned})
			return err
		},
		"set scenarios": func(id bson.ObjectID) error {
			return store.SetScenarios(ctx, id, 0, []model.Scenario{{ID: "S1"}}, 1, nil)
		},
		"verdict": func(id bson.ObjectID) error {
			return store.SetVerdict(ctx, id, model.ScenarioRevs{}, "S1", &model.ScenarioVerdict{ID: "S1"}, model.ScenarioChange{})
		},
		"mark stale":  func(id bson.ObjectID) error { return store.MarkStale(ctx, id, now, 9) },
		"clear stale": func(id bson.ObjectID) error { return store.ClearStale(ctx, id) },
		"save": func(id bson.ObjectID) error {
			t, err := store.FindByID(ctx, id)
			if err != nil {
				return err
			}
			return store.Update(ctx, t)
		},
	}
	n := 0
	for name, write := range writers {
		s.Run(name, func() {
			n++
			t := s.newTask(tenantID, "REV-"+string(rune('A'+n)), bson.NewObjectID())
			who := person
			t.AssigneeID, t.Tags = &who, []model.TagPair{{Key: "home"}}
			t.Links = []model.Link{{URL: url, ByAgent: true}, {URL: "A-1", Key: checked, Kind: "checks"}}
			t.QuestionSeq = 3
			t.Questions = []model.Question{
				{ID: "Q1", Text: "One?"},
				{ID: "Q2", Text: "Two?", Triage: &model.QuestionTriage{State: model.TriageReturned}},
				{ID: "Q3", Text: "Three?", Triage: &model.QuestionTriage{State: model.TriagePending}},
			}
			s.Require().NoError(store.Create(ctx, t))
			// A task from before the counter has no such field.
			_, err := tasks.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: "$unset", Value: bson.D{{Key: model.FieldRev, Value: ""}}}})
			s.Require().NoError(err)

			for want := range int64(2) { // a task without the counter, then with it
				mine, rErr := store.FindByID(ctx, t.ID)
				s.Require().NoError(rErr)
				s.Require().Equal(want, mine.Rev)
				mine.PendingRev = &want
				s.Require().NoError(store.Update(ctx, mine), "nobody wrote in between")
				s.Require().Equal(want+1, mine.Rev, "the copy knows its new counter")
			}
			mine, err := store.FindByID(ctx, t.ID)
			s.Require().NoError(err)
			rev := mine.Rev
			mine.PendingRev = &rev
			s.Require().NoError(write(t.ID))
			got, err := store.FindByID(ctx, t.ID)
			s.Require().NoError(err)
			s.Greater(got.Rev, rev)
			s.Require().ErrorIs(store.Update(ctx, mine), task.ErrTaskChanged)
		})
	}
}
