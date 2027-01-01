//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// An acknowledgement marks only the assignment that its message carried, once, and only
// for its session. A refusal ends the assignment and is kept.
func (s *TaskStorageSuite) TestHandoff_AcknowledgedByItsOwnMessage() {
	ctx := tenantCtx("tenant-handoff-seen")
	t := s.newTask("tenant-handoff-seen", "HA-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	seen := func(c context.Context, session string, message bson.ObjectID, at time.Time) *time.Time {
		s.Require().NoError(s.store.MarkAssignmentsSeen(c, session, []bson.ObjectID{message}, at))
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got.Assignment.SeenAt
	}
	first, second := assignment("s", handoffNow), assignment("s", handoffNow.Add(time.Hour))
	m1, m2 := bson.NewObjectID(), bson.NewObjectID()
	first.MessageID, second.MessageID = m1.Hex(), m2.Hex()
	for _, a := range []*model.Assignment{first, second} {
		ok, err := s.assignAsRead(ctx, t, a, nil, handoffNow)
		s.Require().NoError(err)
		s.Require().True(ok)
	}
	s.Nil(seen(ctx, "s", m1, handoffNow), "late, of the assignment before")
	s.Nil(seen(ctx, "other", m2, handoffNow))
	s.Nil(seen(tenantCtx("tenant-other"), "s", m2, handoffNow))
	s.True(handoffNow.Equal(*seen(ctx, "s", m2, handoffNow)))
	s.True(handoffNow.Equal(*seen(ctx, "s", m2, handoffNow.Add(time.Minute))), "sent again")

	ok, err := s.store.ClearAssignment(ctx, t.ID, second, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "it was read unseen")
	ok, err = s.store.RefuseAssignment(ctx, t.ID, second.ID, nil, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(got.Assignment)
	s.Equal([]model.Refusal{{SessionID: "s", At: handoffNow, AssignedAt: handoffNow}}, got.Refusals)
}

// Every session that refused is kept with its last time, the newest last and of the
// newest ones only.
func (s *TaskStorageSuite) TestHandoff_RefusalsOfSeveralSessions() {
	ctx := tenantCtx("tenant-handoff-refused")
	t := s.newTask("tenant-handoff-refused", "HF-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	refuse := func(session string, minute int) []model.Refusal {
		at := handoffNow.Add(time.Duration(minute) * time.Minute)
		a := assignment(session, at.Add(time.Hour))
		ok, err := s.assignAsRead(ctx, t, a, nil, at)
		s.Require().NoError(err)
		s.Require().True(ok)
		ok, err = s.store.RefuseAssignment(ctx, t.ID, a.ID, nil, at)
		s.Require().NoError(err)
		s.Require().True(ok)
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got.Refusals
	}
	refuse("a", 1)
	refuse("b", 2)
	s.Equal([]model.Refusal{{SessionID: "b", At: handoffNow.Add(2 * time.Minute), AssignedAt: handoffNow}, {SessionID: "a", At: handoffNow.Add(3 * time.Minute), AssignedAt: handoffNow}}, refuse("a", 3))
}
