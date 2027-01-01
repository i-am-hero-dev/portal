//go:build integration

package storage_test

import (
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// An author stays one when later claims pushed its own out of the claim log: the start
// of every claim is kept.
func (s *TaskStorageSuite) TestClaim_StartsOutliveTheClaimLog() {
	ctx := tenantCtx("tenant-starts")
	t := s.newTask("tenant-starts", "DEMO-70", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	const claims = model.MaxClaimLog/2 + 2 // a claim and a release each
	for i := range claims {
		who := fmt.Sprintf("tok#%d", i)
		ok, err := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: who, ActorType: "agent", ActorName: "claude", ClaimedAt: at, ExpiresAt: at.Add(time.Hour)}, at)
		s.Require().NoError(err)
		s.Require().True(ok)
		s.Require().NoError(s.store.AppendClaimEvent(ctx, t.ID, model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: who, At: at}))
		s.Require().NoError(s.store.ClearClaim(ctx, t.ID, who, "", false))
		s.Require().NoError(s.store.AppendClaimEvent(ctx, t.ID, model.ClaimEvent{Action: model.ClaimActionReleased, ByID: who, At: at}))
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(slices.ContainsFunc(got.ClaimLog, func(e model.ClaimEvent) bool { return e.ByID == "tok#0" }), "the log no longer has it")
	s.Require().Len(got.ClaimStarts, claims)
	first := got.ClaimStarts[0]
	s.Equal([]string{"tok#0", "agent", "claude"}, []string{first.ByID, first.ByType, first.ByName})
}
