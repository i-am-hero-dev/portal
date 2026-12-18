//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// A Temporal activity has no HTTP session: the paths it reaches must refuse a
// context without a tenant with an error, not panic (that would crash the
// worker) and not query (that would match every tenant's tasks).
func (s *TaskStorageSuite) TestFindByIDAndUpdate_NoTenantIsRefused() {
	ctx := tenantCtx("tenant-a")
	t := s.newTask("tenant-a", "HERO-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	bare := context.Background()
	s.NotPanics(func() {
		_, err := s.store.FindByID(bare, t.ID)
		s.Require().Error(err)
		s.Equal(401, errx.HTTPStatus(err))
		err = s.store.Update(bare, t)
		s.Require().Error(err)
		s.Equal(401, errx.HTTPStatus(err))
	})

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err, "the tenant's own read still works")
	s.Equal(t.ID, found.ID)
}

// The tier writes are reached from Temporal activities: without a tenant they
// refuse with an error, neither panic nor touch any tenant's task.
func (s *TaskStorageSuite) TestApplyTier_NoTenantIsRefused() {
	ctx := tenantCtx("tenant-a")
	t := s.newTask("tenant-a", "HERO-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	ch := &tasktier.Change{Kind: tasktier.KindActual, State: tasktier.StatePending}
	actual := &tasktier.Actual{State: tasktier.StatePending, Gen: "g1"}
	bare := context.Background()
	s.NotPanics(func() {
		s.Equal(401, errx.HTTPStatus(s.store.ApplyTier(bare, t.ID, ch, actual)))
		_, err := s.store.ApplyActualOnce(bare, t.ID, "g1", ch, actual)
		s.Equal(401, errx.HTTPStatus(err))
		_, err = s.store.ApplyActualFree(bare, t.ID, ch, actual)
		s.Equal(401, errx.HTTPStatus(err))
	})
	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(found.Tier, "nothing was written")
}

// Every tasks-collection query goes through scoped: without a tenant it must
// not panic (a worker would crash) and must not match any tenant's task, so
// ClearStale, which auto-merge reaches, reports not found and changes nothing.
func (s *TaskStorageSuite) TestScoped_NoTenantMatchesNothing() {
	ctx := tenantCtx("tenant-a")
	t := s.newTask("tenant-a", "HERO-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	s.NotPanics(func() {
		err := s.store.ClearStale(context.Background(), t.ID)
		s.Require().Error(err)
		s.Equal(404, errx.HTTPStatus(err))
	})
	_, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
}
