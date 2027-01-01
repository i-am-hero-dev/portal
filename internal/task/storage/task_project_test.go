//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A task never changes its project: its key and its spend by hour are stored
// under it. A move would have to carry both.
func (s *TaskStorageSuite) TestUpdate_DoesNotMoveTheTaskToAnotherProject() {
	ctx := tenantCtx("acme")
	project := bson.NewObjectID()
	t := s.newTask("acme", "DEMO-1", project)
	s.Require().NoError(s.store.Create(ctx, t))
	t.ProjectID, t.Title = bson.NewObjectID(), "Buy blue paint"
	s.Require().NoError(s.store.Update(ctx, t))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("Buy blue paint", got.Title)
	s.Equal(project, got.ProjectID)
}
