//go:build integration

package storage_test

import (
	"context"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func predicted(name string) *tasktier.Change {
	c := &tasktier.Change{Kind: tasktier.KindPredicted, By: tasktier.BySystem, At: utc.Now()}
	if name != "" {
		c.Names = []string{name}
	}
	return c
}

// A prediction run writes over an older run, never over a newer one, never
// over the owner's tier, and a repeat of the same run writes nothing twice.
func (s *TaskStorageSuite) TestApplyPredictedIfNewer_OrderedByRun() {
	ctx := tenantCtx("tenant-pred")
	t := s.newTask("tenant-pred", "PRED-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	ok, err := s.store.ApplyPredictedIfNewer(ctx, t.ID, "g2", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1", predicted("infra"))
	s.Require().NoError(err)
	s.False(ok, "an older run cannot overwrite a newer one")
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1", predicted(""))
	s.Require().NoError(err)
	s.False(ok, "nor clear it")
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g2", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok, "the same run again reports it wrote")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("fix", got.Tier.Predicted)
	s.Len(got.Tier.History, 1, "written once")

	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g3", predicted(""))
	s.Require().NoError(err)
	s.True(ok, "a newer run may clear it")

	s.Require().NoError(s.store.ApplyTier(ctx, t.ID, &tasktier.Change{Kind: tasktier.KindOwner, Names: []string{"addition"}, By: tasktier.ByUser, At: utc.Now()}, nil))
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g4", predicted("fix"))
	s.Require().NoError(err)
	s.False(ok, "the owner's tier stops every prediction")
}

// Runs racing for one task: the newest run's value is what stays.
func (s *TaskStorageSuite) TestApplyPredictedIfNewer_ConcurrentRunsLeaveTheNewest() {
	ctx := tenantCtx("tenant-pred2")
	t := s.newTask("tenant-pred2", "PRED-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	gens := []string{"g1", "g2", "g3", "g4", "g5", "g6"}
	var wg sync.WaitGroup
	for _, g := range gens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.store.ApplyPredictedIfNewer(ctx, t.ID, g, predicted("tier-"+g))
			s.NoError(err)
		}()
	}
	wg.Wait()
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("tier-g6", got.Tier.Predicted)
	s.Equal("g6", got.Tier.PredictedGen)
}

func (s *TaskStorageSuite) TestApplyPredictedIfNewer_NoTenantIsRefused() {
	t := s.newTask("tenant-pred3", "PRED-3", bson.NewObjectID())
	s.Require().NoError(s.store.Create(tenantCtx("tenant-pred3"), t))
	s.NotPanics(func() {
		_, err := s.store.ApplyPredictedIfNewer(context.Background(), t.ID, "g1", predicted("fix"))
		s.Equal(401, errx.HTTPStatus(err))
	})
}

// Once a newer run is marked as started, an older run's write is refused
// although the newer one has not written anything.
func (s *TaskStorageSuite) TestApplyPredictedIfNewer_NewerStartedRunBlocksTheOlderOne() {
	ctx := tenantCtx("tenant-pred")
	t := s.newTask("tenant-pred", "PRED-9", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	ok, err := s.store.MarkPredictionStarted(ctx, t.ID, "g1")
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.MarkPredictionStarted(ctx, t.ID, "g2")
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.MarkPredictionStarted(ctx, t.ID, "g1")
	s.Require().NoError(err)
	s.False(ok, "an older start cannot take the mark back")

	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1", predicted("fix"))
	s.Require().NoError(err)
	s.False(ok, "g1 is no longer the newest started run")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(got.Tier.Predicted)
	s.Empty(got.Tier.History)

	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g2", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok)
}

// Taking over from a run moves the mark only while nothing newer exists: a
// repeat with the same generations goes through, a newer started run or a
// newer written prediction refuses, and the newer run's write still works.
func (s *TaskStorageSuite) TestTakeOverPrediction_OnlyWhileNothingNewerExists() {
	ctx := tenantCtx("tenant-pred")
	t := s.newTask("tenant-pred", "PRED-10", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	started, err := s.store.MarkPredictionStarted(ctx, t.ID, "g1")
	s.Require().NoError(err)
	s.True(started)

	ok, err := s.store.TakeOverPrediction(ctx, t.ID, "g1", "g1z")
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.TakeOverPrediction(ctx, t.ID, "g1", "g1z")
	s.Require().NoError(err)
	s.True(ok, "a repeat after a crash goes through")
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1z", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok, "the taken-over generation writes")
	ok, err = s.store.TakeOverPrediction(ctx, t.ID, "g1", "g1z")
	s.Require().NoError(err)
	s.True(ok, "and a repeat after its write too")

	// A newer run starts: the takeover from g1 must leave its mark alone.
	ok, err = s.store.MarkPredictionStarted(ctx, t.ID, "g5")
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.TakeOverPrediction(ctx, t.ID, "g1", "g1z")
	s.Require().NoError(err)
	s.False(ok, "a newer started run blocks the takeover")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("g5", got.Tier.StartedGen, "its mark is intact")
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g5", predicted("infra"))
	s.Require().NoError(err)
	s.True(ok, "the newer run still writes")

	// A newer prediction that wrote, with no mark left to compare: also refused.
	t2 := s.newTask("tenant-pred", "PRED-11", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t2))
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t2.ID, "g7", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.TakeOverPrediction(ctx, t2.ID, "g1", "g1z")
	s.Require().NoError(err)
	s.False(ok, "a newer written prediction blocks the takeover")

	_, err = s.store.TakeOverPrediction(ctx, t.ID, "g2", "g1")
	s.Error(err, "newGen must come after oldGen")
}
