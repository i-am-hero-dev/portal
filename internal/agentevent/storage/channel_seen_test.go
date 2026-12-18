//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A runner agent polls with via=channel but has no hook: the poll creates
// its session, and later polls only move channelSeenAt.
func TestTouchChannel_CreatesSessionOnce(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_touchchannel")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, store.EnsureIndexes(ctx))

	t0 := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, store.TouchChannel(ctx, "run-sess", t0))
	s, err := store.FindSession(ctx, "run-sess")
	require.NoError(t, err)
	assert.Equal(t, t0, s.LastEventAt.UTC())
	assert.True(t, s.HasLiveChannel(t0.Add(time.Second)))

	t1 := t0.Add(10 * time.Second)
	require.NoError(t, store.TouchChannel(ctx, "run-sess", t1))
	s, err = store.FindSession(ctx, "run-sess")
	require.NoError(t, err)
	assert.Equal(t, t0, s.LastEventAt.UTC(), "a poll is not hook activity")
	assert.Equal(t, t1, s.ChannelSeenAt.UTC())
}
