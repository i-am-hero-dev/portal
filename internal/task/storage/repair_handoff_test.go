//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func (s *repairRig) handOff(ctx context.Context, taskID bson.ObjectID, h model.RepairHandoff) bool {
	s.t.Helper()
	ok, err := s.store.HandOffRepair(ctx, taskID, h)
	s.Require().NoError(err)
	return ok
}

func (s *repairRig) decide(ctx context.Context, taskID bson.ObjectID, h model.RepairHandoff) bool {
	s.t.Helper()
	ok, err := s.store.DecideRepair(ctx, taskID, h)
	s.Require().NoError(err)
	return ok
}

// The hand-over takes the start away: a runner that stalled before it starts nothing, no
// other run gets a grant meanwhile, and the task is free after the decision.
func TestHandOffRepair_EndsTheRun(t *testing.T) {
	t.Parallel()
	for name, started := range map[string]bool{"granted": false, "started": true} {
		t.Run(name, func(t *testing.T) {
			s := repairs(t)
			ctx, k := s.repairTask("tenant-handoff-" + name)
			run, next := bson.NewObjectID(), bson.NewObjectID()
			s.True(s.grant(ctx, k.ID, run))
			if started {
				s.True(s.start(ctx, k.ID, run))
			}
			h := model.RepairHandoff{RunID: run, Try: 1}
			s.True(s.handOff(ctx, k.ID, h))
			s.False(s.start(ctx, k.ID, run))
			s.False(s.grant(ctx, k.ID, next))
			r := s.stored(ctx, k.ID).Repair
			s.Equal(&h, r.Handoff)
			s.False(r.Holds(run))

			s.True(s.decide(ctx, k.ID, h))
			r = s.stored(ctx, k.ID).Repair
			s.True(r.Decided(run))
			s.False(r.Busy())
			s.True(s.claimAt(ctx, k.ID, repairNoon, time.Hour), "a session gets the task again")
			s.Require().NoError(s.store.ClearClaim(ctx, k.ID, "session-1", "", true))
			s.True(s.grant(ctx, k.ID, next))
		})
	}
}

// A run that never had its grant hands over too, and gets none afterwards.
func TestHandOffRepair_WithoutAGrant(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-handoff-none")
	h := model.RepairHandoff{RunID: bson.NewObjectID(), Try: 1}
	s.True(s.handOff(ctx, k.ID, h))
	s.True(s.decide(ctx, k.ID, h))
	s.False(s.grant(ctx, k.ID, h.RunID))
}

// A later try takes over from an earlier one, never the other way round, and the decision
// ends the hand-over for every try.
func TestHandOffRepair_TheNewestTryDecides(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-handoff-tries")
	run := bson.NewObjectID()
	first, second := model.RepairHandoff{RunID: run, Try: 1}, model.RepairHandoff{RunID: run, Try: 2}
	s.True(s.grant(ctx, k.ID, run))
	s.True(s.handOff(ctx, k.ID, first))
	s.False(s.handOff(ctx, k.ID, first), "the same try again")
	s.True(s.handOff(ctx, k.ID, second))
	s.False(s.handOff(ctx, k.ID, first))
	s.False(s.decide(ctx, k.ID, first))
	s.Equal(&second, s.stored(ctx, k.ID).Repair.Handoff)
	s.True(s.decide(ctx, k.ID, second))
	s.False(s.decide(ctx, k.ID, second))
	s.False(s.handOff(ctx, k.ID, model.RepairHandoff{RunID: run, Try: 3}), "it was decided")
	s.False(s.stored(ctx, k.ID).Repair.Busy())
}

// The task belongs to the run of another pull request, or is gone.
func TestHandOffRepair_NotOverAnotherRun(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-handoff-other")
	run, other := bson.NewObjectID(), model.RepairHandoff{RunID: bson.NewObjectID(), Try: 9}
	s.True(s.grant(ctx, k.ID, run))
	s.False(s.handOff(ctx, k.ID, other))
	s.True(s.start(ctx, k.ID, run))
	s.False(s.handOff(ctx, k.ID, other))
	mine := model.RepairHandoff{RunID: run, Try: 1}
	s.False(s.handOff(tenantCtx("other"), k.ID, mine))
	s.True(s.handOff(ctx, k.ID, mine))
	s.False(s.handOff(ctx, k.ID, other))
	s.False(s.decide(ctx, k.ID, other))
	s.False(s.decide(ctx, k.ID, model.RepairHandoff{RunID: other.RunID, Try: mine.Try}), "the same number of another run")
	s.Equal(&mine, s.stored(ctx, k.ID).Repair.Handoff)

	ctx, k = s.repairTask("tenant-handoff-deleted")
	s.Require().NoError(s.store.SoftDelete(ctx, k.ID))
	s.False(s.handOff(ctx, k.ID, mine))
}

// A save of a copy that was read before the hand-over does not bring the grant back, and a
// claim during the hand-over leaves the hand-over alone.
func TestHandOffRepair_SurvivesOtherWrites(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-handoff-save")
	run := bson.NewObjectID()
	s.True(s.grant(ctx, k.ID, run))
	early := s.stored(ctx, k.ID)
	h := model.RepairHandoff{RunID: run, Try: 1}
	s.True(s.handOff(ctx, k.ID, h))
	s.Require().NoError(s.store.Update(ctx, early))
	s.True(s.claimAt(ctx, k.ID, repairNoon, time.Hour))
	r := s.stored(ctx, k.ID).Repair
	s.Nil(r.Grant)
	s.Equal(&h, r.Handoff)
}
