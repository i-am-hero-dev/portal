//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// A tier write sets only its own field, appends to the history, and a later
// general Update (a title edit) does not wipe it.
func (s *TaskStorageSuite) TestApplyTier_WritesFieldAndHistory() {
	ctx := tenantCtx("tenant-tier")
	t := s.newTask("tenant-tier", "TIER-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := utc.Now()

	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{"fix"}, By: tasktier.BySystem, At: now}, nil))
	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindOwner, Names: []string{"addition"}, By: tasktier.ByUser, At: now, Version: "v1"}, nil))
	act := &tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}, Version: "v1"}
	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindActual, Names: act.Names, State: act.State, By: tasktier.BySystem, At: now}, act))

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.Tier)
	s.Equal("fix", got.Tier.Predicted)
	s.Equal("addition", got.Tier.Owner)
	s.Equal(tasktier.StateComplete, got.Tier.Actual.State)
	s.Equal([]string{"contract"}, got.Tier.Actual.Names)
	s.Len(got.Tier.History, 3)

	// A general edit rewrites the task but never the tier.
	got.Title = "renamed"
	s.Require().NoError(s.store.Update(ctx, got))
	again, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("addition", again.Tier.Owner)
	s.Len(again.Tier.History, 3)

	// Clearing the owner's value removes the field and still records it.
	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindOwner, By: tasktier.ByUser, At: now}, nil))
	cleared, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(cleared.Tier.Owner)
	s.Len(cleared.Tier.History, 4)
}

// Another tenant cannot write a task's tier.
func (s *TaskStorageSuite) TestApplyTier_OtherTenantNotFound() {
	t := s.newTask("tenant-t1", "TIER-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(tenantCtx("tenant-t1"), t))
	err := s.store.ApplyTier(tenantCtx("tenant-t2"), t.ID, &tasktier.Change{Kind: tasktier.KindOwner, Names: []string{"fix"}, At: utc.Now()}, nil)
	s.Error(err)
}

// The read of a hand-over completes its pending actual once: a repeat of the
// same read, and a read of a hand-over a newer one replaced, change nothing.
func (s *TaskStorageSuite) TestApplyActualOnce_OnlyTheCurrentPendingGenOnce() {
	ctx := tenantCtx("tenant-tier-once")
	t := s.newTask("tenant-tier-once", "TIER-9", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := utc.Now()
	pending := func(gen string) {
		a := &tasktier.Actual{State: tasktier.StatePending, Gen: gen}
		s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindActual, State: a.State, By: tasktier.BySystem, At: now}, a))
	}
	done := func(gen string) bool {
		a := &tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}}
		ok, err := s.store.ApplyActualOnce(ctx, t.ID, gen, &tasktier.Change{Kind: tasktier.KindActual, Names: a.Names, State: a.State, By: tasktier.BySystem, At: now}, a)
		s.Require().NoError(err)
		return ok
	}

	pending("g1")
	s.True(done("g1"), "the first read of g1 completes it")
	s.False(done("g1"), "a retry of the same read writes nothing")

	pending("g2")
	pending("g3") // a second hand-over replaced g2 before its read finished
	s.False(done("g2"), "the slow read of the older hand-over is dropped")
	s.True(done("g3"))

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(tasktier.StateComplete, got.Tier.Actual.State)
	s.Equal("g3", got.Tier.Actual.Gen)
	s.Len(got.Tier.History, 5, "pending g1, g1, pending g2, pending g3, g3")
}

// A judgement that belongs to no hand-over writes only while the stored actual
// has no generation: it cannot replace a hand-over's pending mark.
func (s *TaskStorageSuite) TestApplyActualFree_NeverReplacesAGeneration() {
	ctx := tenantCtx("tenant-tier-free")
	t := s.newTask("tenant-tier-free", "TIER-8", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := utc.Now()
	free := func(names ...string) bool {
		a := &tasktier.Actual{State: tasktier.StateComplete, Names: names}
		ok, err := s.store.ApplyActualFree(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindActual, Names: names, State: a.State, By: tasktier.BySystem, At: now}, a)
		s.Require().NoError(err)
		return ok
	}

	s.True(free("fix"), "no hand-over yet: it writes")
	pending := &tasktier.Actual{State: tasktier.StatePending, Gen: "g1"}
	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindActual, State: pending.State, By: tasktier.BySystem, At: now}, pending))
	s.False(free("fix"), "a hand-over is pending: it writes nothing")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(tasktier.StatePending, got.Tier.Actual.State)
	s.Equal("g1", got.Tier.Actual.Gen)
	s.Len(got.Tier.History, 2)
}
