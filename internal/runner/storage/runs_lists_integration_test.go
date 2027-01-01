//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A runner of an older lease changes no list of the run.
func TestRunStorage_ListsAreFencedByTheLease(t *testing.T) {
	runs, now := runsOnOwnDatabase(t), utc.Now()
	r := queuedRun(now)
	r.LeaseEpoch, r.Repos = 2, []string{"a"}
	require.NoError(t, runs.Create(context.Background(), r))
	old, current := proto.WithLeaseEpoch(context.Background(), 1), proto.WithLeaseEpoch(context.Background(), 2)
	repos := func() []string {
		t.Helper()
		got, err := runs.Get(context.Background(), "alice", r.ID)
		require.NoError(t, err)
		return got.Repos
	}

	ok, err := runs.PushCapped(old, "alice", r.ID, "repos", "b", 9)
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, runs.ReplaceInList(old, "alice", r.ID, "repos", "a", "theirs"))
	require.NoError(t, runs.Pull(old, "alice", r.ID, "repos", "a"))
	require.Equal(t, []string{"a"}, repos())

	ok, err = runs.PushCapped(current, "alice", r.ID, "repos", "b", 9)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, runs.ReplaceInList(current, "alice", r.ID, "repos", "a", "a-1"))
	require.NoError(t, runs.Pull(current, "alice", r.ID, "repos", "b"))
	require.Equal(t, []string{"a-1"}, repos())
}

// filledRun stores a run with every field set, in the given state, and reads it back.
func filledRun(t *testing.T, runs *storage.RunStorage, state string) *model.Run {
	t.Helper()
	full := &model.Run{}
	filltest.Fill(full)
	full.State = state
	require.NoError(t, runs.Create(context.Background(), full))
	got, err := runs.Get(context.Background(), full.TenantID, full.ID)
	require.NoError(t, err)
	return got
}

// The stop of a person writes its own fields only: of an orchestrator run also since
// when its computer was asked, and that no time ran out. One whose agent has ended is
// left as it is.
func TestRunStorage_StopLiveOfAnOrchestrator(t *testing.T) {
	runs, ctx := runsOnOwnDatabase(t), context.Background()
	before := filledRun(t, runs, model.RunRunning)
	require.True(t, before.Orchestrator.TimedOut)
	get := func() *model.Run {
		t.Helper()
		got, err := runs.Get(ctx, before.TenantID, before.ID)
		require.NoError(t, err)
		return got
	}

	later := before.Orchestrator.OverdueAt.Add(time.Hour)
	ok, err := runs.StopLive(ctx, before.TenantID, before.ID, later)
	require.NoError(t, err)
	require.True(t, ok)
	want := *before
	job := *before.Orchestrator
	job.TimedOut = false
	want.CancelRequested, want.UpdatedAt, want.Orchestrator = true, later, &job
	assert.Equal(t, &want, get(), "the earlier overdueAt is kept")

	require.NoError(t, runs.Set(ctx, before.TenantID, before.ID, bson.D{{Key: "state", Value: model.RunExited}}))
	exited := get()
	require.True(t, exited.Live)
	ok, err = runs.StopLive(ctx, before.TenantID, before.ID, later.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, ok, "its agent has ended")
	assert.Equal(t, exited, get())
}

// A lease writes who took the run and when, and nothing else.
func TestRunStorage_LeaseLeavesTheRest(t *testing.T) {
	runs, ctx := runsOnOwnDatabase(t), context.Background()
	before := filledRun(t, runs, model.RunQueued)

	me, at := bson.NewObjectID(), before.UpdatedAt.Add(time.Hour)
	got, err := runs.Lease(proto.WithLeaseEpoch(ctx, 0), before.TenantID, before.ID, me, "studio", 3, at)
	require.NoError(t, err)
	want, round := *before, 3
	want.TaskRound = &round
	want.State, want.RunnerID, want.RunnerName, want.Confirmed = model.RunPreparing, &me, "studio", false
	want.UpdatedAt, want.LastBeatAt, want.LeaseEpoch = at, &at, before.LeaseEpoch+1
	want.LeasedAt = &at
	assert.Equal(t, &want, got)
}

// The page of a person shows the fifty of their runs that wait longest, and a person
// who leaves has all their live runs found.
func TestRunStorage_WaitingAndLiveOfOwner(t *testing.T) {
	runs, now := runsOnOwnDatabase(t), utc.Now().Truncate(time.Millisecond)
	as := func(tenantID, owner string) context.Context {
		return actor.WithOwner(tenant.Set(context.Background(), tenantID), owner)
	}
	add := func(tenantID, owner, state string, at time.Time) bson.ObjectID {
		t.Helper()
		r := queuedRun(at)
		r.TenantID, r.OwnerID, r.State = tenantID, owner, state
		require.NoError(t, runs.Create(context.Background(), r))
		return r.ID
	}
	var mine []bson.ObjectID
	for i := range 51 {
		mine = append(mine, add("acme", "alice", model.RunWaiting, now.Add(time.Duration(i)*time.Second)))
	}
	running := add("acme", "alice", model.RunRunning, now)
	add("acme", "alice", model.RunCleaned, now)
	add("acme", "bob", model.RunWaiting, now)
	add("other", "alice", model.RunWaiting, now)
	ids := func(found []*model.Run, err error) (out []bson.ObjectID) {
		t.Helper()
		require.NoError(t, err)
		for _, r := range found {
			out = append(out, r.ID)
		}
		return out
	}
	assert.Equal(t, mine[:50], ids(runs.Waiting(as("acme", "alice"))))
	assert.ElementsMatch(t, append(mine, running), ids(runs.LiveOfOwner(as("acme", "alice"))))
}
