//go:build integration

package storage_test

import (
	"context"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

func seed() *tasktier.Change {
	c := predicted("security")
	c.Reason = tasktier.SeedReason
	return c
}

func (s *TaskStorageSuite) saveCorrection(ctx context.Context, id bson.ObjectID, expires time.Time) {
	_, err := s.ses.Collection("tasks").UpdateByID(ctx, id, bson.D{{Key: "$set", Value: bson.D{
		{Key: "reading", Value: model.Reading{ID: bson.NewObjectID(), ExpiresAt: expires,
			Answer: &model.ReadingAnswer{Outcome: model.ReadingReady, Tier: "docs", Gen: "g4"}}}}}})
	s.Require().NoError(err)
}

// The seed is written once, and not over a reader, the owner or a newer run.
func (s *TaskStorageSuite) TestApplySeed_Conditions() {
	ctx := tenantCtx("tenant-seed")
	for i, c := range map[string]struct {
		before func(id bson.ObjectID)
		wrote  bool
	}{
		"a new task": {before: func(bson.ObjectID) {}, wrote: true},
		"an older creation run": {before: func(id bson.ObjectID) {
			_, err := s.store.MarkCreationStarted(ctx, id, "g1")
			s.Require().NoError(err)
		}, wrote: true},
		"a newer run started": {before: func(id bson.ObjectID) {
			_, err := s.store.MarkPredictionStarted(ctx, id, "g9")
			s.Require().NoError(err)
		}},
		"a reader": {before: func(id bson.ObjectID) {
			_, err := s.ses.Collection("tasks").UpdateByID(ctx, id, bson.D{{Key: "$set", Value: bson.D{{Key: "tier.predictedByReader", Value: true}}}})
			s.Require().NoError(err)
		}},
		"the owner": {before: func(id bson.ObjectID) {
			s.Require().NoError(s.store.ApplyTier(ctx, id, &tasktier.Change{Kind: tasktier.KindOwner, Names: []string{"fix"}, By: tasktier.ByUser, At: utc.Now()}, nil))
		}},
		"a reader's correction on its way": {before: func(id bson.ObjectID) {
			s.saveCorrection(ctx, id, utc.Now().Add(time.Hour))
		}},
		"the correction of an expired reading": {before: func(id bson.ObjectID) {
			s.saveCorrection(ctx, id, utc.Now().Add(-time.Hour))
		}, wrote: true},
		"seeded before, the value changed since": {before: func(id bson.ObjectID) {
			_, err := s.store.ApplySeed(ctx, id, "g1", seed())
			s.Require().NoError(err)
			_, err = s.store.ApplyPredictedIfNewer(ctx, id, "g2", predicted("docs"))
			s.Require().NoError(err)
		}},
	} {
		s.Run(i, func() {
			t := s.newTask("tenant-seed", "SEED-"+bson.NewObjectID().Hex(), bson.NewObjectID())
			s.Require().NoError(s.store.Create(ctx, t))
			c.before(t.ID)
			wrote, err := s.store.ApplySeed(ctx, t.ID, "g5", seed())
			s.Require().NoError(err)
			s.Equal(c.wrote, wrote)
		})
	}
}

// Two filers at once leave one entry; the creation run does not come after it, late or
// started late, and an edit still does.
func (s *TaskStorageSuite) TestApplySeed_OnceAndKept() {
	ctx := tenantCtx("tenant-seed2")
	t := s.newTask("tenant-seed2", "SEED-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	ok, err := s.store.MarkCreationStarted(ctx, t.ID, "g1")
	s.Require().NoError(err)
	s.Require().True(ok)
	var wg sync.WaitGroup
	for _, g := range []string{"g2", "g3"} {
		wg.Go(func() {
			_, err := s.store.ApplySeed(ctx, t.ID, g, seed())
			s.NoError(err)
		})
	}
	wg.Wait()

	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1", predicted("fix"))
	s.Require().NoError(err)
	s.False(ok, "a late answer")
	ok, err = s.store.MarkCreationStarted(ctx, t.ID, "g8")
	s.Require().NoError(err)
	s.False(ok, "a late start")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("security", got.Tier.Predicted)
	s.Len(got.Tier.History, 1)

	ok, err = s.store.MarkPredictionStarted(ctx, t.ID, "g9")
	s.Require().NoError(err)
	s.True(ok, "an edit starts")
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g9", predicted("docs"))
	s.Require().NoError(err)
	s.True(ok, "and writes")
}

// A project that cannot have the seed stores none: the pending creation run still writes,
// and a newer edit wins over it.
func (s *TaskStorageSuite) TestCreationRun_WritesAndYieldsToANewerEdit() {
	ctx := tenantCtx("tenant-seed3")
	t := s.newTask("tenant-seed3", "SEED-3", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	ok, err := s.store.MarkCreationStarted(ctx, t.ID, "g1")
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g1", predicted("fix"))
	s.Require().NoError(err)
	s.True(ok, "the creation run writes")
	ok, err = s.store.MarkPredictionStarted(ctx, t.ID, "g2")
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.ApplyPredictedIfNewer(ctx, t.ID, "g2", predicted("docs"))
	s.Require().NoError(err)
	s.True(ok, "and a newer edit wins")
}
