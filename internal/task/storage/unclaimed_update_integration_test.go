//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A claim raises no revision, so a write that needs an unclaimed task says so itself.
func (s *TaskStorageSuite) TestMongo_UpdateRefusesAClaimedTask() {
	ctx := tenantCtx("tenant-unclaimed")
	t := s.newTask("tenant-unclaimed", "UC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	read := s.stored(ctx, t)
	s.claims(ctx, t, handoffNow)
	write := func(at int) error {
		cp, rev, when := *read, read.Rev, handoffNow
		if at > 0 {
			when = when.Add(2 * time.Hour)
		}
		cp.PendingRev, cp.PendingClaim = &rev, &model.ClaimGuard{At: when}
		return s.store.Update(ctx, &cp)
	}

	s.ErrorIs(write(0), task.ErrTaskChanged)
	s.NoError(write(1), "the claim ran out")
}

// A start of claimed work writes only while that claim is the one that holds.
func (s *TaskStorageSuite) TestMongo_UpdateWhileClaimed() {
	ctx := tenantCtx("tenant-while")
	t := s.newTask("tenant-while", "WC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	read := s.stored(ctx, t)
	s.claims(ctx, t, handoffNow)
	held := s.stored(ctx, t).Claim
	write := func(c *model.Claim, at time.Time) error {
		cp, rev := *read, s.stored(ctx, t).Rev
		cp.PendingRev, cp.PendingClaim = &rev, &model.ClaimGuard{At: at, Held: c}
		return s.store.Update(ctx, &cp)
	}
	other := *held
	other.ActorID = "someone"

	s.ErrorIs(write(&other, handoffNow), task.ErrTaskChanged)
	s.ErrorIs(write(held, handoffNow.Add(2*time.Hour)), task.ErrTaskChanged, "it ran out")
	s.NoError(write(held, handoffNow))
}
