//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func (s *TaskStorageSuite) TestAddReference_And_FindByID() {
	ctx := tenantCtx("tenant-ref")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-ref", "REF-1", projectID)
	s.Require().NoError(s.store.Create(ctx, t))

	ref := &model.Reference{
		URL:          "https://github.com/owner/repo/issues/42",
		Label:        "Related issue",
		SourceType:   model.SourceGitHubIssue,
		ExtractedKey: "owner/repo#42",
		AddedAt:      utc.Now(),
		AddedBy:      "tenant-ref",
	}
	s.Require().NoError(s.store.AddReference(ctx, t.ID, ref))

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(found.References, 1)
	s.Equal("https://github.com/owner/repo/issues/42", found.References[0].URL)
	s.Equal("Related issue", found.References[0].Label)
	s.Equal(model.SourceGitHubIssue, found.References[0].SourceType)
	s.Equal("owner/repo#42", found.References[0].ExtractedKey)
}

func (s *TaskStorageSuite) TestAddReference_MultipleReferences() {
	ctx := tenantCtx("tenant-ref-multi")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-ref-multi", "REF-2", projectID)
	s.Require().NoError(s.store.Create(ctx, t))

	refs := []*model.Reference{
		{URL: "https://github.com/o/r/issues/1", SourceType: model.SourceGitHubIssue, AddedAt: utc.Now(), AddedBy: "tenant-ref-multi"},
		{URL: "https://myteam.atlassian.net/browse/PROJ-1", SourceType: model.SourceJira, AddedAt: utc.Now(), AddedBy: "tenant-ref-multi"},
	}
	for _, ref := range refs {
		s.Require().NoError(s.store.AddReference(ctx, t.ID, ref))
	}

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(found.References, 2)
}

func (s *TaskStorageSuite) TestAddReference_TaskNotFound() {
	ctx := tenantCtx("tenant-ref-nf")
	ref := &model.Reference{URL: "https://example.com", AddedAt: utc.Now(), AddedBy: "tenant-ref-nf"}

	err := s.store.AddReference(ctx, bson.NewObjectID(), ref)
	s.ErrorIs(err, task.ErrTaskNotFound)
}

func (s *TaskStorageSuite) TestRemoveReference() {
	ctx := tenantCtx("tenant-ref-rm")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-ref-rm", "REF-3", projectID)
	s.Require().NoError(s.store.Create(ctx, t))

	ref := &model.Reference{URL: "https://example.com/to-remove", AddedAt: utc.Now(), AddedBy: "tenant-ref-rm"}
	s.Require().NoError(s.store.AddReference(ctx, t.ID, ref))

	s.Require().NoError(s.store.RemoveReference(ctx, t.ID, "https://example.com/to-remove"))

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(found.References)
}

func (s *TaskStorageSuite) TestRemoveReference_TaskNotFound() {
	ctx := tenantCtx("tenant-ref-rm-nf")

	err := s.store.RemoveReference(ctx, bson.NewObjectID(), "https://example.com")
	s.ErrorIs(err, task.ErrTaskNotFound)
}

func (s *TaskStorageSuite) TestRemoveReference_URLNotFound() {
	ctx := tenantCtx("tenant-ref-rm-url")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-ref-rm-url", "REF-4", projectID)
	s.Require().NoError(s.store.Create(ctx, t))

	err := s.store.RemoveReference(ctx, t.ID, "https://not-in-refs.com")
	s.Error(err)
}

func (s *TaskStorageSuite) TestAddReference_TenantIsolation() {
	ctxA := tenantCtx("tenant-ref-iso-a")
	ctxB := tenantCtx("tenant-ref-iso-b")
	projectID := bson.NewObjectID()

	t := s.newTask("tenant-ref-iso-a", "REF-ISO", projectID)
	s.Require().NoError(s.store.Create(ctxA, t))

	ref := &model.Reference{URL: "https://example.com/secret", AddedAt: utc.Now(), AddedBy: "tenant-ref-iso-a"}

	// Tenant B cannot add reference to tenant A's task.
	err := s.store.AddReference(ctxB, t.ID, ref)
	s.ErrorIs(err, task.ErrTaskNotFound)

	// Tenant A can add it.
	s.Require().NoError(s.store.AddReference(ctxA, t.ID, ref))

	// Tenant B cannot remove it.
	err = s.store.RemoveReference(ctxB, t.ID, "https://example.com/secret")
	s.ErrorIs(err, task.ErrTaskNotFound)
}
