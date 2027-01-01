//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/storage"
	"iamhero.dev/pkg/utc"
)

// A PRD save and an ordinary project edit write different fields, so
// neither overwrites the other even when both start from the same read.
func (s *ProjectStorageSuite) TestPRD_SaveDoesNotClobberProjectEdit() {
	ctx := tenantCtx("t-prd")
	prd := storage.NewPRDMongoStorage(s.ses)
	s.Require().NoError(prd.EnsureIndexes(context.Background()))

	p := &model.Project{TenantID: "t-prd", Name: "Comics", Key: "DEMO", Description: "old"}
	s.Require().NoError(s.storage.Create(ctx, p))

	stale := *p // the edit form read the project before the PRD was saved
	now := utc.Now().Truncate(time.Millisecond)
	p.PRD, p.PRDUpdatedAt = "## Why it exists\ncomics", &now
	s.Require().NoError(prd.SetPRD(ctx, p, nil))

	before := stale
	stale.Description = "new"
	s.Require().NoError(s.storage.Update(ctx, &before, &stale))

	got, err := s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)
	s.Equal("new", got.Description)
	s.Equal("## Why it exists\ncomics", got.PRD)
	s.NotNil(got.PRDUpdatedAt)
}

func (s *ProjectStorageSuite) TestPRD_VersionsNewestFirstAndTenantScoped() {
	ctx := tenantCtx("t-prd")
	prd := storage.NewPRDMongoStorage(s.ses)
	pid := bson.NewObjectID()
	for _, text := range []string{"v1", "v2"} {
		s.Require().NoError(prd.CreateVersion(ctx, &model.PRDVersion{TenantID: "t-prd", ProjectID: pid, Text: text, ChangedBy: "u", AuthorType: "user"}))
	}
	got, err := prd.FindVersions(ctx, pid, 101)
	s.Require().NoError(err)
	s.Require().Len(got, 2)
	s.Equal("v2", got[0].Text)

	other, err := prd.FindVersions(tenantCtx("t-other"), pid, 101)
	s.Require().NoError(err)
	s.Empty(other)
}

// A miss of the compare-and-set filter is reported as a changed PRD.
func (s *ProjectStorageSuite) TestPRD_SetOnMissingProject() {
	prd := storage.NewPRDMongoStorage(s.ses)
	err := prd.SetPRD(tenantCtx("t-prd"), &model.Project{ID: bson.NewObjectID(), PRD: "x"}, nil)
	s.ErrorIs(err, project.ErrPRDChanged)
}

// Two saves started from the same PRD: the second one is refused, so the
// first is never overwritten unseen.
func (s *ProjectStorageSuite) TestPRD_SetIsCompareAndSet() {
	ctx := tenantCtx("t-prd")
	prd := storage.NewPRDMongoStorage(s.ses)
	p := &model.Project{TenantID: "t-prd", Name: "Cas", Key: "CAS"}
	s.Require().NoError(s.storage.Create(ctx, p))

	t1 := utc.Now().Truncate(time.Millisecond)
	first := *p
	first.PRD, first.PRDUpdatedAt = "first", &t1
	s.Require().NoError(prd.SetPRD(ctx, &first, nil))

	t2 := t1.Add(time.Second)
	second := *p
	second.PRD, second.PRDUpdatedAt = "second", &t2
	s.ErrorIs(prd.SetPRD(ctx, &second, nil), project.ErrPRDChanged, "started from no PRD, but there is one now")
	s.Require().NoError(prd.SetPRD(ctx, &second, &t1), "started from the current PRD")

	got, err := s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)
	s.Equal("second", got.PRD)
}

// ClearDraft removes only the draft it names; a newer one is kept.
func (s *ProjectStorageSuite) TestPRD_ClearDraftOnlyTheNamedOne() {
	ctx := tenantCtx("t-prd")
	prd := storage.NewPRDMongoStorage(s.ses)
	p := &model.Project{TenantID: "t-prd", Name: "Drafts", Key: "DRF"}
	s.Require().NoError(s.storage.Create(ctx, p))

	a := &model.PRDDraft{Text: "A"}
	s.Require().NoError(prd.SetDraft(ctx, p.ID, a))
	time.Sleep(2 * time.Millisecond)
	b := &model.PRDDraft{Text: "B"}
	s.Require().NoError(prd.SetDraft(ctx, p.ID, b))

	cleared, err := prd.ClearDraft(ctx, p.ID, a.ProposedAt)
	s.Require().NoError(err)
	s.False(cleared)
	got, err := s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.PRDDraft)
	s.Equal("B", got.PRDDraft.Text)
	s.Equal(b.Token(), got.PRDDraft.Token(), "the stored time matches the token on the page")

	cleared, err = prd.ClearDraft(ctx, p.ID, b.ProposedAt)
	s.Require().NoError(err)
	s.True(cleared)
	got, err = s.storage.FindByID(ctx, p.ID)
	s.Require().NoError(err)
	s.Nil(got.PRDDraft)
}
