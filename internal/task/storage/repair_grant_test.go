//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestGrantRepair_OneOfTwoRuns(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-grant-two")
	runs, won, errs := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()}, make([]bool, 2), make([]error, 2)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() { won[i], errs[i] = s.store.GrantRepair(ctx, k.ID, runs[i], repairNoon) })
	}
	wg.Wait()
	s.Require().NoError(errs[0])
	s.Require().NoError(errs[1])
	s.Require().NotEqual(won[0], won[1])
	r := s.stored(ctx, k.ID).Repair
	s.Equal(won[0], r.Holds(runs[0]))
	s.Equal(won[1], r.Holds(runs[1]))
	s.Equal(won[0], r.Had(runs[0]), "the loser may still get its grant later")
}

func TestGrantRepair_OnlyAFreeTask(t *testing.T) {
	t.Parallel()
	manual := &model.HeldReason{Kind: "manual"}
	for name, take := range map[string]func(context.Context, *repairRig, *model.Task){
		"held": func(ctx context.Context, s *repairRig, k *model.Task) {
			s.saved(ctx, k.ID, func(t *model.Task) { t.HeldBy = manual })
		},
		"not in review": func(ctx context.Context, s *repairRig, k *model.Task) {
			s.saved(ctx, k.ID, func(t *model.Task) { t.Status = model.StatusInProgress })
		},
		"claimed": func(ctx context.Context, s *repairRig, k *model.Task) {
			s.True(s.claimAt(ctx, k.ID, repairNoon, time.Hour))
		},
		"deleted": func(ctx context.Context, s *repairRig, k *model.Task) {
			s.Require().NoError(s.store.SoftDelete(ctx, k.ID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := repairs(t)
			ctx, k := s.repairTask("tenant-grant-" + name)
			s.False(s.grant(tenantCtx("other"), k.ID, bson.NewObjectID()), "another tenant")
			take(ctx, s, k)
			s.False(s.grant(ctx, k.ID, bson.NewObjectID()))
		})
	}
	s := repairs(t)
	ctx, k := s.repairTask("tenant-grant-expired")
	s.True(s.claimAt(ctx, k.ID, repairNoon.Add(-time.Minute), time.Minute))
	s.True(s.grant(ctx, k.ID, bson.NewObjectID()), "a claim that ran out holds nothing")
}
