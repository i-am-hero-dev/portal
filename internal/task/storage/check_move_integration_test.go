//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// A moved checks link keeps its title and note; it does not move onto a task
// that is checked already, and dropping it leaves the other links.
func (s *TaskStorageSuite) TestMoveAndDropCheck() {
	ctx := tenantCtx("tenant-move-check")
	from, to := bson.NewObjectID(), bson.NewObjectID()
	check := s.newTask("tenant-move-check", "MC-1", bson.NewObjectID())
	check.Links = []model.Link{
		{Kind: model.LinkChecks, URL: "X-1", Key: model.ChecksKey(from), Title: "after a day", Note: "read the logs"},
		{Kind: "doc", URL: "https://example.com/a"},
	}
	s.Require().NoError(s.store.Create(ctx, check))
	log := model.LinkChange{Label: "X-2", By: "alice"}

	moved, err := s.store.MoveCheck(ctx, check.ID, model.ChecksKey(from), model.Link{URL: "X-2", Key: model.ChecksKey(to)}, []model.LinkChange{log})
	s.Require().NoError(err)
	s.True(moved)
	got, err := s.store.FindByID(ctx, check.ID)
	s.Require().NoError(err)
	s.Equal(model.Link{Kind: model.LinkChecks, URL: "X-2", Key: model.ChecksKey(to), Title: "after a day", Note: "read the logs"}, got.Links[0])
	s.Len(got.LinkHistory, 1)

	again := append(got.Links, model.Link{Kind: model.LinkChecks, URL: "X-1", Key: model.ChecksKey(from)})
	got.Links = again
	s.Require().NoError(s.store.Update(ctx, got))
	moved, err = s.store.MoveCheck(ctx, check.ID, model.ChecksKey(from), model.Link{URL: "X-2", Key: model.ChecksKey(to)}, nil)
	s.Require().NoError(err)
	s.False(moved, "it checks that task already")

	s.Require().NoError(s.store.DropCheck(ctx, check.ID, model.ChecksKey(from), log))
	got, err = s.store.FindByID(ctx, check.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Links, 2)
	s.Equal([]string{"X-2", "https://example.com/a"}, []string{got.Links[0].URL, got.Links[1].URL})
}
