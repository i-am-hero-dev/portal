package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Two sessions of one token ("<token>#A", "<token>#B") are two holders:
// session B's claim_task on a task session A holds is refused as claimed,
// and the claim names session A. The fake storage keeps the real rule:
// a claim is taken when free or held by the same actor id.
func TestTaskService_Claim_SecondSessionOfOneTokenIsRefused(t *testing.T) {
	id := bson.NewObjectID()
	var held *taskmodel.Claim
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "HERO-1", Status: "todo", Claim: held}, nil
		},
		setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
			if held != nil && !actor.Holds(c.ActorID, held.ActorID) {
				return false, nil
			}
			held = c
			return true, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	as := func(session string) context.Context {
		return actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#" + session, Type: actor.TypeAgent, Name: "MCP · key tok · session " + session})
	}

	_, err := svc.Claim(as("A"), id.Hex(), 0)
	require.NoError(t, err)
	require.Equal(t, "tok#A", held.ActorID)
	require.Equal(t, "MCP · key tok · session A", held.ActorName, "the claim names session A")

	_, err = svc.Claim(as("B"), id.Hex(), 0)
	require.ErrorIs(t, err, task.ErrTaskClaimed, "session B cannot take session A's task")
	require.ErrorContains(t, err, "MCP · key tok · session A holds it until")
	require.Equal(t, "tok#A", held.ActorID)

	_, err = svc.Claim(as("A"), id.Hex(), 0)
	require.NoError(t, err, "session A renews its own claim")
}

// The refusal tells a client that does not name itself how to go on when the
// claim may be its own; other callers only read who holds the task.
func TestTaskService_WhyClaimed(t *testing.T) {
	now := utc.Now()
	const sameID, releaseFirst = "pass the session_id it was claimed with", "release_task first"
	for _, tc := range []struct{ caller, holder, hint string }{
		{"tok", "tok#codex-a", sameID},
		{"tok#codex-a", "tok", releaseFirst},
		{"tok#codex-b", "tok#codex-a", ""},
		{"tok", "tok#7-100-5", ""},
		{"other", "tok#codex-a", ""},
		{"other", "tok", ""},
	} {
		tk := &taskmodel.Task{ID: bson.NewObjectID(), Claim: &taskmodel.Claim{ActorID: tc.holder, ActorType: "agent", ActorName: "H", ExpiresAt: now.Add(time.Hour)}}
		svc, _ := newTestService(t, &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return tk, nil }}, &mockProjectStorage{})
		err := svc.whyClaimed(context.Background(), tk.ID, actor.Actor{ID: tc.caller, Type: actor.TypeAgent}, now)
		require.ErrorIs(t, err, task.ErrTaskClaimed)
		require.ErrorContains(t, err, "H holds it until")
		for _, hint := range []string{sameID, releaseFirst} {
			if hint == tc.hint {
				require.ErrorContains(t, err, hint, tc.caller+" / "+tc.holder)
			} else {
				require.NotContains(t, err.Error(), hint, tc.caller+" / "+tc.holder)
			}
		}
	}
}

// A repair run works on the task: nobody holds a claim, and trying again at once is no use.
func TestTaskService_WhyClaimed_ARepairRunWorks(t *testing.T) {
	run := bson.NewObjectID()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Repair: &taskmodel.Repair{Started: &run}}
	svc, _ := newTestService(t, &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return tk, nil }}, &mockProjectStorage{})
	err := svc.whyClaimed(context.Background(), tk.ID, actor.Actor{ID: "tok", Type: actor.TypeAgent}, utc.Now())
	require.ErrorIs(t, err, task.ErrTaskClaimed)
	require.ErrorContains(t, err, "the task is free when that run ends")
}

// A client that names its session only when it claims adds scenarios as the
// token; they still wait for the owner.
func TestSameSessionHeldClaim_ClaimedBySessionID(t *testing.T) {
	now := utc.Now()
	log := []taskmodel.ClaimEvent{{Action: taskmodel.ClaimActionClaimed, ByID: "tok#codex-a", ByType: "agent", At: now.Add(-time.Hour)}}
	live := &taskmodel.Task{Claim: &taskmodel.Claim{ActorID: "tok#codex-a", ActorType: "agent", ExpiresAt: now.Add(time.Hour)}}
	for _, tk := range []*taskmodel.Task{live, {ClaimLog: log}} {
		require.True(t, sameSessionHeldClaim(tk, actor.Actor{ID: "tok", Type: actor.TypeAgent}))
		require.False(t, sameSessionHeldClaim(tk, actor.Actor{ID: "tok#codex-b", Type: actor.TypeAgent}))
	}
}

// The plugin updates while the session works: from then on its calls carry the
// start mark. The claim it holds stays its own, with its start and its beats,
// and moves to the new name; the session cannot pass for another one that never
// held the task.
func TestTaskService_Claim_KeptWhenThePluginUpdates(t *testing.T) {
	now := utc.Now()
	since := now.Add(-20 * time.Minute)
	held := &taskmodel.Claim{ActorID: "tok#7-100", ActorType: "agent", ClaimedAt: since, ExpiresAt: now.Add(time.Hour), Beats: []time.Time{since}}
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: "in_progress", Claim: held,
		ClaimLog: []taskmodel.ClaimEvent{{Action: taskmodel.ClaimActionClaimed, ByID: "tok#7-100", ByType: "agent", At: since}}}
	var stored *taskmodel.Claim
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return tk, nil },
		setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
			stored = c
			return true, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	updated := actor.Actor{ID: "tok#7-100-5", Type: actor.TypeAgent}
	_, err := svc.Claim(actor.Set(tenant.Set(context.Background(), "t1"), updated), tk.ID.Hex(), 0)
	require.NoError(t, err)
	require.Equal(t, "tok#7-100-5", stored.ActorID)
	require.Equal(t, since, stored.ClaimedAt, "a renewal, not a new claim")
	require.Len(t, stored.Beats, 2)

	require.True(t, sameSessionHeldClaim(tk, updated))
	tk.Claim = nil
	require.True(t, sameSessionHeldClaim(tk, updated), "read from the claim log")
	require.False(t, sameSessionHeldClaim(tk, actor.Actor{ID: "tok#7-200-5", Type: actor.TypeAgent}))
	require.True(t, taskmodel.ClaimEvent{HolderID: "tok#7-100", ByID: "tok#7-100-5"}.ReleasedOwn())
}

// The owner releases the claim they looked at. One that lapsed or is somebody
// else's by now stays.
func TestTaskService_ReleaseHeldBy(t *testing.T) {
	now := utc.Now()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: "in_progress",
		Claim: &taskmodel.Claim{ActorID: "tok#7-100-5", ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}}
	var cleared []string
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return tk, nil },
		clearClaimExactFn: func(_ context.Context, _ bson.ObjectID, actorID string, claimedAt time.Time) error {
			require.Equal(t, now, claimedAt, "the very claim that was checked")
			cleared = append(cleared, actorID)
			return nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	ctx := tenant.Set(context.Background(), "t1")

	_, err := svc.ReleaseHeldBy(ctx, tk.ID.Hex(), "tok#7-200-6")
	require.ErrorIs(t, err, task.ErrClaimNotHeld)
	require.Empty(t, cleared)
	_, err = svc.ReleaseHeldBy(ctx, tk.ID.Hex(), "tok#7-100-5")
	require.NoError(t, err)
	require.Equal(t, []string{"tok#7-100-5"}, cleared)

	tk.Claim.ExpiresAt = now.Add(-time.Minute)
	_, err = svc.ReleaseHeldBy(ctx, tk.ID.Hex(), "tok#7-100-5")
	require.ErrorIs(t, err, task.ErrClaimNotHeld, "expired")
}
