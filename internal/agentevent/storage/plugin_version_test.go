//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The machine's builds: seen per machine and tenant, "last" from the most
// recently active session.
func TestMachinePluginVersion(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_pluginversion")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, store.EnsureIndexes(ctx))

	t0 := utc.Now()
	apply := func(sid, machine, v string, at time.Time) {
		require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: sid, Machine: machine, PluginVersion: v, At: at}))
	}
	apply("s1", "mac", "v1", t0)
	apply("s2", "mac", "v2", t0.Add(time.Minute))
	apply("s3", "laptop", "v3", t0.Add(2*time.Minute))

	seen, last, err := store.MachinePluginVersion(ctx, "mac", "v1")
	require.NoError(t, err)
	assert.True(t, seen)
	assert.Equal(t, "v2", last)
	seen, _, err = store.MachinePluginVersion(ctx, "mac", "v3")
	require.NoError(t, err)
	assert.False(t, seen, "v3 ran on another machine")

	other := tenant.Set(context.Background(), "u2")
	seen, last, err = store.MachinePluginVersion(other, "mac", "v1")
	require.NoError(t, err)
	assert.False(t, seen)
	assert.Empty(t, last)
}
