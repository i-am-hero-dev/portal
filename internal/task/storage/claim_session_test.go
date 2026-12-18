//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Two sessions of one token claim as "<token>#<session>": each is its own
// holder, and the second cannot take the first one's task; an ended run's
// sweep by token id frees the claims of all its sessions.
func (s *TaskStorageSuite) TestClaim_SessionsOfOneTokenAreSeparateHolders() {
	ctx := tenantCtx("tenant-sess")
	t1 := s.newTask("tenant-sess", "SES-1", bson.NewObjectID())
	t2 := s.newTask("tenant-sess", "SES-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t1))
	s.Require().NoError(s.store.Create(ctx, t2))
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	lease := func(actor string) *model.Claim {
		return &model.Claim{ActorID: actor, ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
	}
	tok := bson.NewObjectID().Hex()

	ok, err := s.store.SetClaim(ctx, t1.ID, lease(tok+"#a1b2c3-100"), now)
	s.Require().NoError(err)
	s.True(ok, "session A takes the task")
	ok, err = s.store.SetClaim(ctx, t1.ID, lease(tok+"#a1b2c3-200"), now)
	s.Require().NoError(err)
	s.False(ok, "session B of the same token cannot take it over")

	ok, err = s.store.SetClaim(ctx, t2.ID, lease(tok+"#a1b2c3-200"), now)
	s.Require().NoError(err)
	s.True(ok)
	freed, err := s.store.ClearClaimsOfActors(ctx, []string{tok})
	s.Require().NoError(err)
	s.ElementsMatch([]bson.ObjectID{t1.ID, t2.ID}, freed, "the token's sweep frees every session's claim")
}
