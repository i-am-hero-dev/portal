//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// A withdrawal ends the assignment as it was read: one that was already seen then ends,
// also when its message was acknowledged again, and another one of the same session stays.
func (s *TaskStorageSuite) TestHandoff_ClearOfASeenAssignment() {
	ctx := tenantCtx("tenant-handoff-clear")
	t := s.newTask("tenant-handoff-clear", "HC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	message := bson.NewObjectID()
	first := assignment("s", handoffNow.Add(time.Hour))
	first.MessageID = message.Hex()
	ok, err := s.assignAsRead(ctx, t, first, nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	s.Require().NoError(s.store.MarkAssignmentsSeen(ctx, "s", []bson.ObjectID{message}, handoffNow))
	read, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.store.MarkAssignmentsSeen(ctx, "s", []bson.ObjectID{message}, handoffNow.Add(time.Minute)))
	ok, err = s.store.ClearAssignment(ctx, t.ID, read.Assignment, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.True(ok, "seen when it was read, and seen again")

	second := assignment("s", handoffNow.Add(2*time.Hour))
	ok, err = s.assignAsRead(ctx, t, second, nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.ClearAssignment(ctx, t.ID, read.Assignment, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "it ended and the session got another")
}
