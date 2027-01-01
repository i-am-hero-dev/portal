//go:build integration

package storage_test

import (
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func (s *TaskStorageSuite) TestSetTag_KeyHoldsSeveralValues() {
	ctx := tenantCtx("tenant-tags")
	t := s.newTask("tenant-tags", "TAG-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "home"}, "you", "bob"))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "acme"}, "you", ""))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "globex"}, "you", ""))

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("bob", got.TagHistory[0].ByID, "the person of the entry is kept")
	s.Equal([]model.TagPair{{Key: "home"}, {Key: "client", Value: "acme"}, {Key: "client", Value: "globex"}}, got.Tags)

	// The same pair twice is a no-op, bare or with a value.
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "home"}, "you", ""))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "acme"}, "you", ""))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Tags, 3)
	s.Len(got.TagHistory, 3, "no-op adds are not logged")

	// One value goes; then the bare key removes the rest.
	s.Require().NoError(s.store.RemoveTag(ctx, t.ID, model.TagPair{Key: "client", Value: "acme"}, "you", "bob"))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("bob", got.TagHistory[len(got.TagHistory)-1].ByID, "also of a removal")
	s.Equal([]model.TagPair{{Key: "home"}, {Key: "client", Value: "globex"}}, got.Tags)
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "initech"}, "you", ""))
	s.Require().NoError(s.store.RemoveTag(ctx, t.ID, model.TagPair{Key: "client"}, "you", ""))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal([]model.TagPair{{Key: "home"}}, got.Tags)
}

func (s *TaskStorageSuite) TestSetTag_RejectsOverCap() {
	ctx := tenantCtx("tenant-tags")
	t := s.newTask("tenant-tags", "TAG-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	for i := range model.MaxTagsPerTask {
		s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: fmt.Sprintf("k%d", i)}, "you", ""))
	}

	err := s.store.SetTag(ctx, t.ID, model.TagPair{Key: "one-too-many"}, "you", "")
	s.Require().Error(err)
	var de *errx.Error
	s.Require().ErrorAs(err, &de)
	s.Equal(errx.KindValidation, de.Kind())
	// Re-adding a pair the task has is still fine at the cap.
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "k0"}, "you", ""))
}

func (s *TaskStorageSuite) TestRemoveTag() {
	ctx := tenantCtx("tenant-tags")
	t := s.newTask("tenant-tags", "TAG-3", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "home"}, "you", ""))

	s.Require().NoError(s.store.RemoveTag(ctx, t.ID, model.TagPair{Key: "home"}, "you", ""))
	err := s.store.RemoveTag(ctx, t.ID, model.TagPair{Key: "home"}, "you", "")
	var de *errx.Error
	s.Require().ErrorAs(err, &de)
	s.Equal(errx.KindNotFound, de.Kind())
}

func (s *TaskStorageSuite) TestSetTag_OtherTenantCannotTouch() {
	t := s.newTask("tenant-a", "TAG-4", bson.NewObjectID())
	s.Require().NoError(s.store.Create(tenantCtx("tenant-a"), t))

	err := s.store.SetTag(tenantCtx("tenant-b"), t.ID, model.TagPair{Key: "x"}, "you", "")
	s.Require().Error(err)
	got, err := s.store.FindByID(tenantCtx("tenant-a"), t.ID)
	s.Require().NoError(err)
	s.Empty(got.Tags)
}

// Every tag change is logged in the same update, with who made it.
func (s *TaskStorageSuite) TestTagHistory_LogsAddChangeRemove() {
	ctx := tenantCtx("tenant-taglog")
	t := s.newTask("tenant-taglog", "TAG-5", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "acme"}, "work agent", ""))
	s.Require().NoError(s.store.SetTag(ctx, t.ID, model.TagPair{Key: "client", Value: "globex"}, "you", ""))
	s.Require().NoError(s.store.RemoveTag(ctx, t.ID, model.TagPair{Key: "client"}, "you", ""))

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.TagHistory, 3)
	s.Empty(got.Tags, "removing the bare key drops both values")
	s.Equal(model.TagChange{Key: "client", Value: "acme", By: "work agent", At: got.TagHistory[0].At}, got.TagHistory[0])
	s.Equal("globex", got.TagHistory[1].Value)
	s.True(got.TagHistory[2].Removed)
	s.Equal("you", got.TagHistory[2].By)
}
