//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Every refusal of work of the hand-out is kept, also of the same task, and no other one.
func (s *TaskStorageSuite) TestRefusals_ByTheHandOut() {
	ctx := tenantCtx("tenant-handoff-work")
	t := s.newTask("tenant-handoff-work", "HW-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	for i, c := range []struct {
		byID, note string
		kept       int
	}{
		{model.HandOutActor, model.WorkNote, 1},
		{model.HandOutActor, "sent back", 1},
		{"tok", model.WorkNote, 1},
		{model.HandOutActor, model.WorkNote, 2},
	} {
		a := assignment("s", handoffNow.Add(time.Hour))
		a.ByID, a.Note = c.byID, c.note
		ok, err := s.assignAsRead(ctx, t, a, nil, handoffNow)
		s.Require().NoError(err)
		s.Require().True(ok, "assignment %d", i)
		ok, err = s.store.RefuseAssignment(ctx, t.ID, a.ID, nil, handoffNow)
		s.Require().NoError(err)
		s.Require().True(ok, "refusal %d", i)
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		s.Len(got.WorkRefusals, c.kept, "%s %s", c.byID, c.note)
		t = got
	}
}
