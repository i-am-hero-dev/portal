//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// Whatever took the task between the grant and the start takes the right to start for good,
// also when it was undone and also when the write was decided before the grant.
func TestStartRepair_NotAfterATakeover(t *testing.T) {
	t.Parallel()
	release := func(ctx context.Context, s *repairRig, id bson.ObjectID) {
		s.Require().NoError(s.store.ClearClaim(ctx, id, "session-1", "", true))
	}
	hold := func(t *model.Task) { t.HeldBy = &model.HeldReason{Kind: "manual"} }
	lift := func(t *model.Task) { t.HeldBy = nil }
	to := func(status string) func(*model.Task) { return func(t *model.Task) { t.Status = status } }
	early := repairNoon.Add(-time.Minute)
	for name, take := range map[string]func(context.Context, *repairRig, bson.ObjectID){
		"claim": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			s.True(s.claimAt(ctx, id, repairNoon, time.Hour))
		},
		"claim released": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			s.True(s.claimAt(ctx, id, repairNoon, time.Hour))
			release(ctx, s, id)
		},
		"late renewal": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			ok, err := s.store.RenewClaim(ctx, id, early, repairNoon.Add(time.Hour))
			s.Require().NoError(err)
			s.True(ok)
			release(ctx, s, id)
		},
		"hold": func(ctx context.Context, s *repairRig, id bson.ObjectID) { s.saved(ctx, id, hold) },
		"hold lifted": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			s.saved(ctx, id, hold)
			s.saved(ctx, id, lift)
		},
		"moved": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			s.saved(ctx, id, to(model.StatusInProgress))
		},
		"moved and back": func(ctx context.Context, s *repairRig, id bson.ObjectID) {
			s.saved(ctx, id, to(model.StatusInProgress))
			s.saved(ctx, id, to(model.StatusReview))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := repairs(t)
			ctx, k := s.repairTask("tenant-start-" + name)
			s.True(s.claimAt(ctx, k.ID, early, time.Minute), "a claim that has run out by noon")
			run := bson.NewObjectID()
			s.True(s.grant(ctx, k.ID, run))
			take(ctx, s, k.ID)
			s.False(s.start(ctx, k.ID, run))
			s.False(s.stored(ctx, k.ID).Repair.Busy())
			s.False(s.grant(ctx, k.ID, run), "a run gets one grant in its life")
		})
	}
}

// The start came first: it is found again after a lost answer, also over a hold, and no
// claim or renewal gets the task while the agent works.
func TestStartRepair_KeepsSessionsOut(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-started")
	early := repairNoon.Add(-time.Minute)
	s.True(s.claimAt(ctx, k.ID, early, time.Minute))
	run := bson.NewObjectID()
	s.True(s.grant(ctx, k.ID, run))
	s.saved(ctx, k.ID, func(t *model.Task) { t.Title = "Price list" })
	s.False(s.start(ctx, k.ID, bson.NewObjectID()), "another run")
	s.True(s.start(ctx, k.ID, run), "a save of the title takes nothing away")
	s.False(s.start(ctx, k.ID, bson.NewObjectID()), "another run, after the start")
	s.False(s.grant(ctx, k.ID, bson.NewObjectID()), "no second run while the agent works")
	s.False(s.claimAt(ctx, k.ID, repairNoon, time.Hour))
	ok, err := s.store.RenewClaim(ctx, k.ID, early, repairNoon.Add(time.Hour))
	s.Require().NoError(err)
	s.False(ok)
	s.saved(ctx, k.ID, func(t *model.Task) { t.HeldBy = &model.HeldReason{Kind: "manual"} })
	s.True(s.start(ctx, k.ID, run))
	r := s.stored(ctx, k.ID).Repair
	s.Nil(r.Grant)
	s.Equal(run, *r.Started)
	_, err = s.store.StartRepair(ctx, bson.NewObjectID(), run, repairNoon)
	s.Require().ErrorIs(err, task.ErrTaskNotFound)
}

// Some writes leave the grant on the task: a deletion, or one that is not a save. The start
// looks at the task itself too.
func TestStartRepair_OnlyOnAFreeTask(t *testing.T) {
	t.Parallel()
	claim := &model.Claim{ActorID: "session-1", ActorType: "agent", ClaimedAt: repairNoon, ExpiresAt: repairNoon.Add(time.Hour)}
	for name, field := range map[string]bson.E{
		"not in review": {Key: "status", Value: model.StatusInProgress},
		"held":          {Key: "heldBy", Value: model.HeldReason{Kind: "manual"}},
		"claimed":       {Key: "claim", Value: claim},
	} {
		t.Run(name, func(t *testing.T) {
			s := repairs(t)
			ctx, k := s.repairTask("tenant-start-free-" + name)
			run := bson.NewObjectID()
			s.True(s.grant(ctx, k.ID, run))
			_, err := s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: k.ID}, {Key: "tenantID", Value: k.TenantID}}, bson.D{{Key: "$set", Value: bson.D{field}}})
			s.Require().NoError(err)
			s.True(s.stored(ctx, k.ID).Repair.Holds(run), "the grant is still there")
			s.False(s.start(ctx, k.ID, run))
		})
	}
	s := repairs(t)
	ctx, k := s.repairTask("tenant-start-deleted")
	run := bson.NewObjectID()
	s.True(s.grant(ctx, k.ID, run))
	s.Require().NoError(s.store.SoftDelete(ctx, k.ID))
	_, err := s.store.StartRepair(ctx, k.ID, run, repairNoon)
	s.Require().ErrorIs(err, task.ErrTaskNotFound)
}
