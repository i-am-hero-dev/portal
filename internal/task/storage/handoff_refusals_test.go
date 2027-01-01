//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
)

// Many sessions give the same step back, one after the other: the first stays refused, so
// it is not handed that step again until something new came.
func (s *TaskStorageSuite) TestHandoff_RefusalsOfManySessionsAreKept() {
	ctx := tenantCtx("tenant-handoff-many")
	t := s.newTask("tenant-handoff-many", "HM-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	refuse := func(i int) {
		at := handoffNow.Add(time.Duration(i) * time.Minute)
		a := assignment(fmt.Sprintf("s-%d", i), at.Add(time.Hour))
		ok, err := s.assignAsRead(ctx, t, a, nil, at)
		s.Require().NoError(err)
		s.Require().True(ok, "assignment %d", i)
		ok, err = s.store.RefuseAssignment(ctx, t.ID, a.ID, nil, at)
		s.Require().NoError(err)
		s.Require().True(ok, "refusal %d", i)
	}
	const sessions = 201
	for i := range sessions {
		refuse(i)
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Refusals, sessions)
	s.Equal("s-0", got.Refusals[0].SessionID)
	last := handoffNow.Add(sessions * time.Minute)
	handAgain := func(since time.Time) bool {
		ok, err := s.assignAsRead(ctx, got, assignment("s-0", last.Add(time.Hour)), &task.AssignWhen{Status: got.Status, NotRefusedSince: since}, last)
		s.Require().NoError(err)
		return ok
	}
	s.False(handAgain(handoffNow.Add(-time.Minute)), "the first of them is not handed the same step again")
	s.True(handAgain(last), "it is after a new back or an answer")
}
