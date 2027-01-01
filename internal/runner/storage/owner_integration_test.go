//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestSharedTenantRunnerOwnerAndQueue(t *testing.T) {
	ctx := tenant.Set(context.Background(), "team")
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("runner_owner")
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	machines := storage.NewMongoStorage(ses)
	runs := storage.NewRunStorage(ses)
	require.NoError(t, machines.EnsureIndexes(ctx))

	alice := actor.WithPerson(ctx, "alice")
	bob := actor.WithPerson(ctx, "bob")
	machine := &model.Runner{TenantID: "team", OwnerID: "alice", TokenHash: "alice-device"}
	require.NoError(t, machines.Create(alice, machine))
	visible, err := machines.FindActive(alice)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	visible, err = machines.FindActive(bob)
	require.NoError(t, err)
	require.Empty(t, visible)
	require.ErrorIs(t, machines.Revoke(bob, machine.ID, utc.Now()), runner.ErrNotFound)
	require.ErrorIs(t, machines.RequestRemove(bob, machine.ID, model.RemoveRequest{Path: "/work"}, time.Time{}), runner.ErrNotFound)

	require.ErrorIs(t, machines.SetSeat(bob, machine.ID, "bob"), runner.ErrNotFound)
	require.Error(t, machines.RequestDefault(bob, machine.ID, "work"))
	nobody, err := machines.FindActive(ctx) // a key without a maker
	require.NoError(t, err)
	require.Empty(t, nobody)

	// A machine from before shared tenants stays with the tenant's person.
	require.NoError(t, machines.Create(ctx, &model.Runner{TenantID: "alice", TokenHash: "old-device"}))
	personal := tenant.Set(context.Background(), "alice")
	visible, err = machines.FindActive(actor.WithPerson(personal, "alice"))
	require.NoError(t, err)
	require.Len(t, visible, 1)
	visible, err = machines.FindActive(actor.WithPerson(personal, "bob"))
	require.NoError(t, err)
	require.Empty(t, visible)

	run := &model.Run{TenantID: "team", OwnerID: "alice", TaskID: bson.NewObjectID(), State: model.RunQueued}
	require.NoError(t, runs.Create(alice, run))
	_, err = runs.OldestQueued(bob, "team", "bob", bson.NewObjectID(), nil, model.RunnerPipelines(machine), true, true)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	queued, err := runs.OldestQueued(alice, "team", "alice", machine.ID, nil, model.RunnerPipelines(machine), true, true)
	require.NoError(t, err)
	require.Equal(t, run.ID, queued.ID)
	shared, err := runs.ListByTask(bob, run.TaskID, 10)
	require.NoError(t, err)
	require.Len(t, shared, 1, "shared task run history stays visible")

	require.NoError(t, runs.Set(ctx, "team", run.ID, bson.D{{Key: "state", Value: model.RunWaiting}}))
	for who, want := range map[string]int{"alice": 1, "bob": 0} {
		waiting, werr := runs.Waiting(actor.WithPerson(ctx, who))
		require.NoError(t, werr)
		require.Len(t, waiting, want, who)
	}
}
