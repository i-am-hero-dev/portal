//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Two writers read the project at the same time. A write of another field keeps
// what the first one wrote; a write of the same field is refused.
func (s *ProjectStorageSuite) TestUpdate_TwoWritersOneRead() {
	ctx := tenantCtx("tenant-overlap")
	p := &model.Project{TenantID: "tenant-overlap", Name: "Portal", Key: "DEMO", Overview: "original"}
	s.Require().NoError(s.storage.Create(ctx, p))
	read, err := s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)

	agent := *read
	agent.Overview = "agent wrote meanwhile"
	agent.Settings.StatusWorkflow = &taskmodel.StatusWorkflow{Statuses: []string{"todo", "done"}}
	s.Require().NoError(s.storage.Update(ctx, read, &agent))

	person := *read
	person.Description = "about" // empty and maybe missing in the document
	person.Area = "Work"         // missing in the document
	person.Settings.StuckAfterMinutes = 30
	s.Require().NoError(s.storage.Update(ctx, read, &person))

	late := *read
	late.Name, late.Overview = "New name", "person's text"
	s.Require().ErrorIs(s.storage.Update(ctx, read, &late), project.ErrProjectChanged)

	got, err := s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)
	s.Equal("agent wrote meanwhile", got.Overview)
	s.Equal("about", got.Description)
	s.Equal("Work", got.Area)
	s.Equal(30, got.Settings.StuckAfterMinutes)
	s.Require().NotNil(got.Settings.StatusWorkflow, "the setting next to it is not touched")
	s.Equal("Portal", got.Name, "nothing of a refused write is saved")

	s.ErrorIs(s.storage.Update(ctx, &model.Project{ID: bson.NewObjectID()}, &late), project.ErrProjectNotFound)
}
