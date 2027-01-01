//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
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

// The plugin updates in a running session, so its name gets a start mark. The
// claim taken under the old name is renewed, listed and released as its own.
// Another process never gets it. The claims have no person here: with one, any
// token of that person may release.
func (s *TaskStorageSuite) TestClaim_KeptWhenTheSessionNameGetsAMark() {
	ctx := tenantCtx("tenant-mark")
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tok := bson.NewObjectID().Hex()
	before, after := tok+"#7-100", tok+"#7-100-5"
	lease := func(actor string) *model.Claim {
		return &model.Claim{ActorID: actor, ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
	}
	claim := func(t *model.Task, actor string) bool {
		ok, err := s.store.SetClaim(ctx, t.ID, lease(actor), now)
		s.Require().NoError(err)
		return ok
	}
	released, renewed := s.newTask("tenant-mark", "MRK-1", bson.NewObjectID()), s.newTask("tenant-mark", "MRK-2", bson.NewObjectID())
	for _, t := range []*model.Task{released, renewed} {
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().True(claim(t, before))
		s.False(claim(t, tok+"#7-200-5"), "another process of the token")
		s.ErrorIs(s.store.ClearClaim(ctx, t.ID, tok+"#7-200-5", "", false), task.ErrClaimNotHeld)
	}
	mine, err := s.store.ClaimedBy(ctx, after, now)
	s.Require().NoError(err)
	s.Len(mine, 2)

	s.Require().NoError(s.store.ClearClaim(ctx, released.ID, after, "", false), "released under the new name")

	s.True(claim(renewed, after), "renewed under the new name")
	s.False(claim(renewed, before), "the new name is not given back")
	s.False(claim(renewed, tok+"#7-100-6"), "a later process with the same pid")
	s.Require().NoError(s.store.ClearClaim(ctx, renewed.ID, after, "", false))
}

// A client that names its session only in claim_task asks for its tasks as the
// token: it gets those claimed under its session ids and as the token, not
// those of a claude process on the same token.
func (s *TaskStorageSuite) TestClaimedBy_TokenGetsTheClaimsOfItsSessionIDs() {
	ctx := tenantCtx("tenant-sids")
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tok := bson.NewObjectID().Hex()
	for i, holder := range []string{tok, tok + "#codex-a", tok + "#7-100-5", tok + "0#codex-a"} {
		t := s.newTask("tenant-sids", fmt.Sprintf("SID-%d", i+1), bson.NewObjectID())
		s.Require().NoError(s.store.Create(ctx, t))
		ok, err := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: holder, ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}, now)
		s.Require().NoError(err)
		s.Require().True(ok)
	}
	keys := func(actorID string) []string {
		got, err := s.store.ClaimedBy(ctx, actorID, now)
		s.Require().NoError(err)
		out := make([]string, len(got))
		for i, t := range got {
			out[i] = t.Key
		}
		return out
	}
	s.ElementsMatch([]string{"SID-1", "SID-2"}, keys(tok))
	s.Equal([]string{"SID-2"}, keys(tok+"#codex-a"))
	s.Empty(keys(tok + "#codex-b"))
}

// A release decided on a claim that has since been replaced (expired, then
// taken by another session) clears nothing; the claim it was decided on does clear.
func (s *TaskStorageSuite) TestClaim_ClearExactLeavesANewerClaimant() {
	ctx := tenantCtx("tenant-exact")
	t1 := s.newTask("tenant-exact", "EXC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t1))
	old := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	now := old.Add(2 * time.Hour)
	tok := bson.NewObjectID().Hex()
	lease := func(actor string, at time.Time) *model.Claim {
		return &model.Claim{ActorID: actor, ActorType: "agent", ClaimedAt: at, ExpiresAt: at.Add(30 * time.Minute)}
	}
	_, err := s.store.SetClaim(ctx, t1.ID, lease(tok+"#a", old), old)
	s.Require().NoError(err)
	// A's lease lapsed; B takes the task.
	ok, err := s.store.SetClaim(ctx, t1.ID, lease(tok+"#b", now), now)
	s.Require().NoError(err)
	s.Require().True(ok)

	s.ErrorIs(s.store.ClearClaimExact(ctx, t1.ID, tok+"#a", old), task.ErrClaimNotHeld)
	got, err := s.store.FindByID(ctx, t1.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.Claim)
	s.Equal(tok+"#b", got.Claim.ActorID)

	s.ErrorIs(s.store.ClearClaimExact(ctx, t1.ID, tok+"#b", old), task.ErrClaimNotHeld, "same holder, other generation")
	s.Require().NoError(s.store.ClearClaimExact(ctx, t1.ID, tok+"#b", now))
	got, err = s.store.FindByID(ctx, t1.ID)
	s.Require().NoError(err)
	s.Nil(got.Claim)
}

// The watchdog and the Sessions page ask who holds a batch of tasks and who
// waits on the owner: only an active claim of a named session counts, only an
// unanswered question counts, and nothing leaks across tenants.
func (s *TaskStorageSuite) TestClaim_TaskHolds() {
	ctx := tenantCtx("tenant-hold")
	a := s.newTask("tenant-hold", "HLD-1", bson.NewObjectID())
	b := s.newTask("tenant-hold", "HLD-2", bson.NewObjectID())
	c := s.newTask("tenant-hold", "HLD-3", bson.NewObjectID())
	answered := utc.Now()
	a.Questions = []model.Question{
		{ID: "Q1", Text: "open one", SessionID: "s-a", AskedAt: answered},
		{ID: "Q2", Text: "done one", SessionID: "s-x", AskedAt: answered, Answer: "yes", AnsweredAt: &answered},
		{ID: "Q3", Text: "unnamed", AskedAt: answered},
	}
	for _, t := range []*model.Task{a, b, c} {
		s.Require().NoError(s.store.Create(ctx, t))
	}
	now := utc.Now()
	lease := func(actor string, until time.Time) *model.Claim {
		return &model.Claim{ActorID: actor, ActorType: "agent", ClaimedAt: now.Add(-time.Hour), ExpiresAt: until}
	}
	_, err := s.store.SetClaim(ctx, a.ID, lease("tok#s-a", now.Add(10*time.Minute)), now)
	s.Require().NoError(err)
	_, err = s.store.SetClaim(ctx, b.ID, lease("tok#s-b", now.Add(-time.Minute)), now.Add(-time.Hour))
	s.Require().NoError(err)

	got, err := s.store.TaskHolds(ctx, []bson.ObjectID{a.ID, b.ID, c.ID})
	s.Require().NoError(err)
	s.Equal(model.Hold{ClaimActor: "tok#s-a", QuestionSessions: []string{"s-a", ""}}, got[a.ID], "answered questions are left out")
	s.Equal(model.Hold{}, got[b.ID], "an expired claim holds nothing")
	s.Equal(model.Hold{}, got[c.ID])
	s.True(got[a.ID].Asks("s-a", false), "it named itself")
	s.True(got[a.ID].Asks("s-b", true), "the unnamed one is the holder's")
	s.False(got[a.ID].Asks("s-b", false))
	other, err := s.store.TaskHolds(tenantCtx("someone-else"), []bson.ObjectID{a.ID})
	s.Require().NoError(err)
	s.Empty(other)
}

// A deleted task keeps its claim and questions in the database, but nobody
// holds it: it is answered as held by nobody, not left out.
func (s *TaskStorageSuite) TestClaim_TaskHolds_DeletedTask() {
	ctx := tenantCtx("tenant-hold-del")
	tk := s.newTask("tenant-hold-del", "HLD-1", bson.NewObjectID())
	now := utc.Now()
	tk.Questions = []model.Question{{ID: "Q1", Text: "open one", SessionID: "s-a", AskedAt: now}}
	s.Require().NoError(s.store.Create(ctx, tk))
	_, err := s.store.SetClaim(ctx, tk.ID, &model.Claim{ActorID: "tok#s-a", ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}, now)
	s.Require().NoError(err)
	s.Require().NoError(s.store.SoftDelete(ctx, tk.ID))

	got, err := s.store.TaskHolds(ctx, []bson.ObjectID{tk.ID})
	s.Require().NoError(err)
	s.Equal(map[bson.ObjectID]model.Hold{tk.ID: {}}, got)
}

// The end of a claim is written on its own record, in the update that clears it, as
// the number of status changes before it.
func (s *TaskStorageSuite) TestClaim_EndsOnItsOwnRecord() {
	ctx := tenantCtx("tenant-ends")
	t := s.newTask("tenant-ends", "END-1", bson.NewObjectID())
	t.StatusHistory = nil
	s.Require().NoError(s.store.Create(ctx, t))
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	take := func(who string, since time.Time, beats ...time.Time) bool {
		ok, err := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: who, ActorType: "agent", ClaimedAt: since, ExpiresAt: at.Add(time.Hour), Beats: beats}, at)
		s.Require().NoError(err)
		return ok
	}
	edit := func(op, field string, value any) {
		_, err := s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: op, Value: bson.D{{Key: field, Value: value}}}})
		s.Require().NoError(err)
	}
	ends := func() []string {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		out := make([]string, 0, len(got.ClaimStarts))
		for _, c := range got.ClaimStarts {
			end := "goes on"
			if c.EndedAfter != nil {
				end = fmt.Sprint(*c.EndedAfter)
			}
			out = append(out, c.ByID+" "+end)
		}
		return out
	}

	s.Require().True(take("a", at))
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "a", "", false))
	s.False(take("a", at, at, at), "a renewal of a claim that was released meanwhile")
	s.Require().True(take("b", at), "in the same millisecond")
	s.Require().ErrorIs(s.store.ClearClaim(ctx, t.ID, "a", "", false), task.ErrClaimNotHeld)
	s.Equal([]string{"a 0", "b goes on"}, ends())
	edit("$push", "statusHistory", model.StatusChange{From: model.StatusReview, To: model.StatusTodo, ChangedAt: at})
	s.Require().True(take("b", at, at, at), "a renewal")
	freed, err := s.store.ClearClaimsOfActors(ctx, []string{"b"})
	s.Require().NoError(err)
	s.Len(freed, 1)
	s.Equal([]string{"a 0", "b 1"}, ends(), "the end of one claim leaves the other's alone")
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "", "", true), "forced, with no claim on the task")
	s.Equal([]string{"a 0", "b 1"}, ends())

	s.Require().True(take("c", at.Add(time.Minute)))
	edit("$pop", "claimStarts", 1)
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "c", "", false), "a claim from before the records")
	s.Equal([]string{"a 0", "b 1"}, ends())
	s.Require().True(take("d", at))
	edit("$unset", "claimStarts", "")
	s.Require().NoError(s.store.ClearClaim(ctx, t.ID, "d", "", false), "a task without records")
	s.Empty(ends())
}
