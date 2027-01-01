//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The message of a step to settle a text is shown only while that step runs: the same
// assignment, the same text and reading, and nobody has taken or ended the task.
func (s *TaskStorageSuite) TestSettling_AnEndedStepIsNone() {
	ctx := tenantCtx("tenant-settling")
	answered := handoffNow.Add(-time.Minute)
	reading := func(outcome, hash string) *model.Reading {
		return &model.Reading{ID: bson.NewObjectID(), Hash: hash, SessionID: "reader", StartedAt: answered, ExpiresAt: answered, Outcome: outcome, AnsweredAt: &answered}
	}
	set := func(key string, value any) bson.D {
		return bson.D{{Key: "$set", Value: bson.D{{Key: key, Value: value}}}}
	}
	i := 0
	for name, tc := range map[string]struct {
		end  func(t *model.Task) bson.D
		runs bool
	}{
		"it runs": {func(*model.Task) bson.D { return set("priority", "high") }, true},
		"withdrawn": {func(*model.Task) bson.D {
			return bson.D{{Key: "$unset", Value: bson.D{{Key: "assignment", Value: ""}}}}
		}, false},
		"its time is over":     {func(*model.Task) bson.D { return set("assignment.expiresAt", handoffNow) }, false},
		"another description":  {func(*model.Task) bson.D { return set("description", "settled") }, false},
		"another title":        {func(*model.Task) bson.D { return set("title", "clearer") }, false},
		"another reading":      {func(t *model.Task) bson.D { return set("reading", reading(model.ReadingBack, t.TextHash())) }, false},
		"found ready":          {func(t *model.Task) bson.D { return set("reading", reading(model.ReadingReady, t.TextHash())) }, false},
		"the task was closed":  {func(*model.Task) bson.D { return set("status", model.StatusDone) }, false},
		"the task was deleted": {func(*model.Task) bson.D { return set("deletedAt", handoffNow) }, false},
		"a person has the task": {func(*model.Task) bson.D {
			return set("claim", &model.Claim{ActorID: "alice", ActorType: "user", ClaimedAt: handoffNow, ExpiresAt: handoffNow.Add(time.Hour)})
		}, false},
		"another step of the same session": {func(*model.Task) bson.D {
			return bson.D{{Key: "$set", Value: bson.D{{Key: "assignment.id", Value: bson.NewObjectID()}, {Key: "assignment.messageID", Value: bson.NewObjectID().Hex()}}}}
		}, false},
	} {
		i++
		t := s.newTask("tenant-settling", fmt.Sprintf("ST-%d", i), bson.NewObjectID())
		t.Reading = reading(model.ReadingBack, t.TextHash())
		message, a := bson.NewObjectID(), assignment("one", handoffNow.Add(time.Hour))
		a.MessageID, a.Settle = message.Hex(), &t.Reading.ID
		t.Assignment = a
		s.Require().NoError(s.store.Create(ctx, t))
		_, err := s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, tc.end(t))
		s.Require().NoError(err)
		got, err := s.store.Settling(ctx, []bson.ObjectID{message}, handoffNow)
		s.Require().NoError(err)
		s.Equal(tc.runs, len(got) == 1, name)
	}
}
