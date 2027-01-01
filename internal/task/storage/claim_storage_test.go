//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func (s *TaskStorageSuite) TestClaim_Lifecycle() {
	ctx := tenantCtx("tenant-claim")
	t := s.newTask("tenant-claim", "CLM-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	lease := func(actor string, at time.Time) *model.Claim {
		return &model.Claim{ActorID: actor, ActorType: "agent", ClaimedAt: at, ExpiresAt: at.Add(30 * time.Minute)}
	}

	ok, err := s.store.SetClaim(ctx, t.ID, lease("agent-a", now), now)
	s.Require().NoError(err)
	s.True(ok, "free task")

	ok, err = s.store.SetClaim(ctx, t.ID, lease("agent-b", now), now)
	s.Require().NoError(err)
	s.False(ok, "held by agent-a")

	ok, err = s.store.SetClaim(ctx, t.ID, lease("agent-a", now.Add(10*time.Minute)), now.Add(10*time.Minute))
	s.Require().NoError(err)
	s.True(ok, "owner renews")

	later := now.Add(41 * time.Minute) // a's renewed lease ended at +40m
	ok, err = s.store.SetClaim(ctx, t.ID, lease("agent-b", later), later)
	s.Require().NoError(err)
	s.True(ok, "expired lease can be taken over")

	s.Require().ErrorIs(s.store.ClearClaim(ctx, t.ID, "agent-a", "", false), task.ErrClaimNotHeld)
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "agent-b", "", false))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(got.Claim)

	_, err = s.store.SetClaim(tenantCtx("other"), t.ID, lease("agent-x", now), now)
	s.Require().ErrorIs(err, task.ErrTaskNotFound, "other tenant cannot claim")
}

// The same person (ownerID) may release with a newer token but not take the
// claim over or renew it; a different person may not release. Claims without ownerID keep the old token rule.
func (s *TaskStorageSuite) TestClaim_SameOwnerOtherToken() {
	ctx := tenantCtx("tenant-owner")
	t := s.newTask("tenant-owner", "OWN-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	lease := func(actor, owner string) *model.Claim {
		return &model.Claim{ActorID: actor, OwnerID: owner, ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
	}

	ok, err := s.store.SetClaim(ctx, t.ID, lease("token-1", "user-1"), now)
	s.Require().NoError(err)
	s.True(ok)

	ok, err = s.store.SetClaim(ctx, t.ID, lease("token-2", "user-2"), now)
	s.Require().NoError(err)
	s.False(ok, "another person cannot take an active claim")
	ok, err = s.store.SetClaim(ctx, t.ID, lease("token-2", ""), now)
	s.Require().NoError(err)
	s.False(ok, "a caller without owner cannot take it")

	s.Require().ErrorIs(s.store.ClearClaim(ctx, t.ID, "token-3", "user-2", false), task.ErrClaimNotHeld)
	s.Require().ErrorIs(s.store.ClearClaim(ctx, t.ID, "token-3", "", false), task.ErrClaimNotHeld)

	ok, err = s.store.SetClaim(ctx, t.ID, lease("token-2", "user-1"), now)
	s.Require().NoError(err)
	s.False(ok, "another token of the same person cannot take an active claim")
	ok, err = s.store.SetClaim(ctx, t.ID, lease("token-1", "user-1"), now)
	s.Require().NoError(err)
	s.True(ok, "the same token renews")
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "token-9", "user-1", false), "same person releases with a third token")
}

func (s *TaskStorageSuite) TestClaim_Renew() {
	ctx := tenantCtx("tenant-renew")
	t := s.newTask("tenant-renew", "REN-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	ok, err := s.store.RenewClaim(ctx, t.ID, now, now.Add(time.Hour))
	s.Require().NoError(err)
	s.False(ok, "no claim: nothing is created")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(got.Claim)

	_, err = s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: "a", ClaimedAt: now, ExpiresAt: now.Add(10 * time.Minute), Beats: []time.Time{now}}, now)
	s.Require().NoError(err)

	ok, err = s.store.RenewClaim(ctx, t.ID, now, now.Add(40*time.Minute))
	s.Require().NoError(err)
	s.True(ok)
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(got.Claim.ExpiresAt.Equal(now.Add(40 * time.Minute)))
	s.Len(got.Claim.Beats, 2, "renewal adds a beat")

	ok, err = s.store.RenewClaim(ctx, t.ID, now, now.Add(20*time.Minute))
	s.Require().NoError(err)
	s.False(ok, "never shortens a lease")

	ok, err = s.store.RenewClaim(ctx, t.ID, now.Add(2*time.Hour), now.Add(3*time.Hour))
	s.Require().NoError(err)
	s.False(ok, "an expired claim is not revived")

	ok, err = s.store.RenewClaim(tenantCtx("other"), t.ID, now, now.Add(5*time.Hour))
	s.Require().NoError(err)
	s.False(ok, "other tenant cannot renew")
}

func (s *TaskStorageSuite) TestClaim_AppendEventKeepsNewest() {
	ctx := tenantCtx("tenant-clog")
	t := s.newTask("tenant-clog", "CLG-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for i := range model.MaxClaimLog + 3 {
		ev := model.ClaimEvent{Action: model.ClaimActionReleased, ByID: "b", ByType: "user", At: now.Add(time.Duration(i) * time.Minute)}
		s.Require().NoError(s.store.AppendClaimEvent(ctx, t.ID, ev))
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.ClaimLog, model.MaxClaimLog)
	s.True(got.ClaimLog[len(got.ClaimLog)-1].At.Equal(now.Add(time.Duration(model.MaxClaimLog+2) * time.Minute)))

	s.Require().NoError(s.store.AppendClaimEvent(tenantCtx("other"), t.ID, model.ClaimEvent{Action: "claimed"}))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.ClaimLog, model.MaxClaimLog, "other tenant cannot write")
}

// An ended run's claim is dropped by its name; a claim held by
// anyone else is left alone.
func (s *TaskStorageSuite) TestClaim_ClearClaimsOfActors() {
	ctx := tenantCtx("tenant-runclaim")
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	claim := func(t *model.Task, actorID string) {
		c := &model.Claim{ActorID: actorID, ActorName: "Run RUN-1", ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
		ok, err := s.store.SetClaim(ctx, t.ID, c, now)
		s.Require().NoError(err)
		s.Require().True(ok)
	}
	parent := s.newTask("tenant-runclaim", "RUN-1", bson.NewObjectID())
	sub := s.newTask("tenant-runclaim", "RUN-2", parent.ProjectID)
	newer := s.newTask("tenant-runclaim", "RUN-3", parent.ProjectID)
	for _, t := range []*model.Task{parent, sub, newer} {
		s.Require().NoError(s.store.Create(ctx, t))
	}
	claim(parent, "tok-old")
	claim(sub, "tok-old")   // the run's agent claimed a subtask too
	claim(newer, "tok-new") // a newer run of the same name: other token

	freed, err := s.store.ClearClaimsOfActors(tenantCtx("other"), []string{"tok-old"})
	s.Require().NoError(err)
	s.Empty(freed, "another tenant cannot")

	freed, err = s.store.ClearClaimsOfActors(ctx, []string{"tok-old"})
	s.Require().NoError(err)
	s.ElementsMatch([]bson.ObjectID{parent.ID, sub.ID}, freed)
	got, err := s.store.FindByID(ctx, newer.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.Claim, "the newer run keeps its claim")
	s.Equal("tok-new", got.Claim.ActorID)

	freed, err = s.store.ClearClaimsOfActors(ctx, nil)
	s.Require().NoError(err)
	s.Empty(freed)
}

// The renewal from the hook is no word of the holder: the task still waits. The next
// holder does not take the wait over.
func (s *TaskStorageSuite) TestClaim_TheRenewalKeepsTheWait() {
	ctx := tenantCtx("tenant-wait")
	t := s.newTask("tenant-wait", "WAIT-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	wait := &model.ClaimWait{For: "CI run 12", At: now}
	_, err := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: "a", ClaimedAt: now, ExpiresAt: now.Add(time.Hour), Waits: wait}, now)
	s.Require().NoError(err)
	ok, err := s.store.RenewClaim(ctx, t.ID, now.Add(time.Minute), now.Add(2*time.Hour))
	s.Require().NoError(err)
	s.True(ok)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(wait, got.Claim.Waits)

	later := now.Add(3 * time.Hour)
	_, err = s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: "b", ClaimedAt: later, ExpiresAt: later.Add(time.Hour)}, later)
	s.Require().NoError(err)
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(got.Claim.Waits)
}
