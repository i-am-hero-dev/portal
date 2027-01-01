//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

var endAt = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// claimedBy stores a task with a claim of holder, last renewed at beat.
func (s *TaskStorageSuite) claimedBy(ctx context.Context, key, holder, person string, beat time.Time) *model.Task {
	t := s.newTask(tenant.MustGet(ctx), key, bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.take(ctx, t, holder, person, beat)
	return t
}

func (s *TaskStorageSuite) take(ctx context.Context, t *model.Task, holder, person string, at time.Time) {
	c := &model.Claim{ActorID: holder, ActorType: "agent", OwnerID: person, ClaimedAt: at, ExpiresAt: at.Add(time.Hour), Beats: []time.Time{at}}
	ok, err := s.store.SetClaim(ctx, t.ID, c, at)
	s.Require().NoError(err)
	s.Require().True(ok)
}

func (s *TaskStorageSuite) endedKeys(ctx context.Context, e *model.EndedHolder, of ...*model.Task) (keys []string) {
	got, err := s.store.ClaimsOfEnded(ctx, e, endAt)
	s.Require().NoError(err)
	for _, g := range got {
		for _, t := range of {
			if t.ID == g.ID {
				keys = append(keys, t.Key)
			}
		}
	}
	s.Len(got, len(keys))
	return keys
}

func (s *TaskStorageSuite) TestReleaseEnded_OnlyOwn() {
	ctx := actor.WithPerson(tenantCtx("tenant-ended"), "alice")
	before := endAt.Add(-time.Minute)
	all := []*model.Task{
		s.claimedBy(ctx, "END-1", "tok#7-100-5", "alice", before),
		s.claimedBy(ctx, "END-2", "tok#7-100", "alice", before), // the same process, before its plugin gave it a mark
		s.claimedBy(ctx, "END-3", "tok#7-100-6", "alice", before),
		s.claimedBy(ctx, "END-4", "tok#7-1001-5", "alice", before),
		s.claimedBy(ctx, "END-5", "tok2#7-100-5", "alice", before),
		s.claimedBy(ctx, "END-6", "mcp#codex-a1", "alice", before), // the runner that tells the end has another token
		s.claimedBy(ctx, "END-7", "mcp#codex-a1", "bob", before),
		s.claimedBy(ctx, "END-8", "mcp#codex-a11", "alice", before),
		s.claimedBy(ctx, "END-9", "mcp#codex-a", "alice", before),
		s.claimedBy(ctx, "END-10", "mcp", "alice", before),
		s.claimedBy(ctx, "END-11", "tok#7-100-5", "alice", endAt.Add(-2*time.Hour)), // it ran out
	}
	s.ElementsMatch([]string{"END-1", "END-2"}, s.endedKeys(ctx, &model.EndedHolder{SessionID: "s1", Processes: []string{"tok#7-100-5"}, At: endAt}, all...))
	s.ElementsMatch([]string{"END-6"}, s.endedKeys(ctx, &model.EndedHolder{SessionID: "codex-a1", At: endAt}, all...))
	s.Empty(s.endedKeys(ctx, &model.EndedHolder{}, all...))
	s.Empty(s.endedKeys(tenantCtx("tenant-other"), &model.EndedHolder{SessionID: "codex-a1", Processes: []string{"tok#7-100-5"}, At: endAt}, all...))
}

// The claim ran out after it was read, and the task was taken again: by another
// session, or by one with the same name.
func (s *TaskStorageSuite) TestReleaseEnded_ANewerClaimStays() {
	ctx := tenantCtx("tenant-ended-new")
	for key, next := range map[string]string{"END-1": "tok#7-300-1", "END-2": "tok#7-100-5"} {
		t := s.claimedBy(ctx, key, "tok#7-100-5", "", endAt.Add(-59*time.Minute))
		e := &model.EndedHolder{Processes: []string{"tok#7-100-5"}, At: endAt}
		held, err := s.store.ClaimsOfEnded(ctx, e, endAt)
		s.Require().NoError(err)
		s.Require().Len(held, 1)
		s.take(ctx, t, next, "", endAt.Add(2*time.Minute))
		s.ErrorIs(s.store.ClearClaimOfEnded(ctx, t.ID, held[0].Claim, e, endAt), task.ErrClaimNotHeld, next)
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		s.Require().NotNil(got.Claim)
		s.Equal(next, got.Claim.ActorID)
		s.Require().NoError(s.store.SoftDelete(ctx, t.ID)) // out of the way of the next one
	}
}

// A Codex session is opened again under the same id and renews its claim before the
// end is handled, also in the very millisecond of the end.
func (s *TaskStorageSuite) TestReleaseEnded_RenewedSinceTheEnd() {
	ctx := actor.WithPerson(tenantCtx("tenant-ended-renewed"), "alice")
	t := s.claimedBy(ctx, "END-1", "mcp#codex-a1", "alice", endAt.Add(-40*time.Minute))
	e := &model.EndedHolder{SessionID: "codex-a1", At: endAt}
	held, err := s.store.ClaimsOfEnded(ctx, e, endAt)
	s.Require().NoError(err)
	s.Require().Len(held, 1)
	ok, err := s.store.RenewClaim(ctx, t.ID, endAt, endAt.Add(time.Hour))
	s.Require().NoError(err)
	s.Require().True(ok)
	s.ErrorIs(s.store.ClearClaimOfEnded(ctx, t.ID, held[0].Claim, e, endAt), task.ErrClaimNotHeld)
	s.Empty(s.endedKeys(ctx, e, t))
	s.Equal([]string{"END-1"}, s.endedKeys(ctx, &model.EndedHolder{SessionID: "codex-a1", At: endAt.Add(time.Millisecond)}, t), "the next end takes it")
}
