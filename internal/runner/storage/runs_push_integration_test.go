//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestRunStorage_ClaimWaitingPush_OncePerTransition(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_run_push")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	ctx := context.Background()

	now := time.Now().UTC()
	r := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), TaskKey: "HERO-1", Mode: model.ModeHandsOn, State: model.RunRunning, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r))

	ok, err := runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.False(t, ok, "not waiting: nothing to claim")

	require.NoError(t, runs.Set(ctx, "t", r.ID, bson.D{{Key: "state", Value: model.RunWaiting}, {Key: "waitingAt", Value: now}}))
	ok, err = runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.False(t, ok, "the same transition is claimed once")
	ok, err = runs.ClaimWaitingPush(ctx, "other", r.ID)
	require.NoError(t, err)
	require.False(t, ok, "another tenant's id never matches")

	// A claim whose send failed is released and can be taken again.
	require.NoError(t, runs.ReleaseWaitingPush(ctx, "t", r.ID))
	ok, err = runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.True(t, ok)

	// Back to running, then waiting again: a new transition earns a new claim.
	later := now.Add(5 * time.Minute)
	require.NoError(t, runs.Set(ctx, "t", r.ID, bson.D{{Key: "state", Value: model.RunRunning}}))
	ok, err = runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.False(t, ok, "running again: stale news")
	require.NoError(t, runs.Set(ctx, "t", r.ID, bson.D{{Key: "state", Value: model.RunWaiting}, {Key: "waitingAt", Value: later}}))
	ok, err = runs.ClaimWaitingPush(ctx, "t", r.ID)
	require.NoError(t, err)
	require.True(t, ok)
}
