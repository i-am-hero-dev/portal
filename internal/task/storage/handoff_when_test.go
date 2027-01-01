//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A conditional assignment is refused when the task is under review, has another status or
// was changed since it was read, such as by a new question or a date.
func (s *TaskStorageSuite) TestHandoff_WhenTheTaskChanged() {
	ctx := tenantCtx("tenant-handoff-when")
	for name, tc := range map[string]struct {
		key    string
		set    bson.D
		stored bool
	}{
		"unchanged":      {"HW-1", bson.D{{Key: "title", Value: "same read"}}, true},
		"under review":   {"HW-2", bson.D{{Key: "reviewHold", Value: reviewHold(handoffNow.Add(time.Hour))}}, false},
		"handed over":    {"HW-3", bson.D{{Key: "status", Value: model.StatusReview}}, false},
		"changed since":  {"HW-4", bson.D{{Key: "updatedAt", Value: handoffNow.Add(time.Minute)}}, false},
		"assigned since": {"HW-5", bson.D{{Key: "assignment", Value: assignment("other", handoffNow.Add(time.Hour))}}, false},
	} {
		t := s.newTask("tenant-handoff-when", tc.key, bson.NewObjectID())
		s.Require().NoError(s.store.Create(ctx, t))
		read, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		_, err = s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: "$set", Value: tc.set}})
		s.Require().NoError(err)
		ok, err := s.store.SetAssignment(ctx, read, assignment("s", handoffNow.Add(time.Hour)), &task.AssignWhen{Status: read.Status, UpdatedAt: &read.UpdatedAt}, handoffNow)
		s.Require().NoError(err)
		s.Equal(tc.stored, ok, name)
	}
}

// The step to settle a text is written only for the text and the reading as they were read,
// and not for a session that refused it since the reader or the owner said something new.
func (s *TaskStorageSuite) TestHandoff_SettleStep() {
	ctx := tenantCtx("tenant-handoff-settle")
	answered := handoffNow.Add(-time.Hour)
	for name, tc := range map[string]struct {
		key    string
		set    bson.D
		stored bool
	}{
		"as read":             {"HS-1", bson.D{{Key: "title", Value: "same read"}}, true},
		"another reading":     {"HS-2", bson.D{{Key: "reading.id", Value: bson.NewObjectID()}}, false},
		"found ready":         {"HS-3", bson.D{{Key: "reading.outcome", Value: model.ReadingReady}}, false},
		"edited since":        {"HS-4", bson.D{{Key: "rev", Value: 7}}, false},
		"it refused since":    {"HS-5", bson.D{{Key: "refusals", Value: []model.Refusal{{SessionID: "s", At: handoffNow}}}}, false},
		"it refused before":   {"HS-6", bson.D{{Key: "refusals", Value: []model.Refusal{{SessionID: "s", At: answered.Add(-time.Hour)}}}}, true},
		"another one refused": {"HS-7", bson.D{{Key: "refusals", Value: []model.Refusal{{SessionID: "other", At: handoffNow}}}}, true},
	} {
		t := s.newTask("tenant-handoff-settle", tc.key, bson.NewObjectID())
		t.Reading = &model.Reading{ID: bson.NewObjectID(), SessionID: "reader", StartedAt: answered, ExpiresAt: answered, Outcome: model.ReadingBack, AnsweredAt: &answered}
		s.Require().NoError(s.store.Create(ctx, t))
		read, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		_, err = s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: "$set", Value: tc.set}})
		s.Require().NoError(err)
		if tc.key == "HS-5" || tc.key == "HS-6" || tc.key == "HS-7" { // the refusal was there when it was read
			read, err = s.store.FindByID(ctx, t.ID)
			s.Require().NoError(err)
		}
		a := assignment("s", handoffNow.Add(time.Hour))
		a.Settle = &t.Reading.ID
		ok, err := s.store.SetAssignment(ctx, read, a, nil, handoffNow)
		s.Require().NoError(err)
		s.Equal(tc.stored, ok, name)
	}
}
