//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A project's sessions by task intervals: only the project's own task keys
// (HERO-1 matches HERO, HEROIC-1 and HERO-x do not), only intervals that
// are open or ended inside the window, and only the tenant's.
func TestIntervalsForProject(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_room_activity")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	ctx := tenant.Set(context.Background(), "u1")
	other := tenant.Set(context.Background(), "u2")
	now := utc.Now()
	since := now.Add(-24 * time.Hour)
	bind := func(c context.Context, session, key string, at time.Time) {
		t.Helper()
		require.NoError(t, store.BindInterval(c, session, model.Binding{TaskID: bson.NewObjectID(), TaskKey: key}, at))
	}
	bind(ctx, "open", "HERO-1", now.Add(-72*time.Hour)) // still held: counts
	bind(ctx, "recent", "HERO-2", now.Add(-3*time.Hour))
	require.NoError(t, store.CloseIntervals(ctx, "recent", now.Add(-time.Hour)))
	bind(ctx, "old", "HERO-3", now.Add(-72*time.Hour))
	require.NoError(t, store.CloseIntervals(ctx, "old", now.Add(-48*time.Hour)))
	bind(ctx, "lookalike", "HEROIC-1", now.Add(-time.Hour))
	bind(other, "foreign", "HERO-5", now.Add(-time.Hour))

	ivs, err := store.IntervalsForProject(ctx, "HERO", since)
	require.NoError(t, err)
	got := map[string]bool{}
	for _, iv := range ivs {
		got[iv.SessionID] = true
	}
	assert.Equal(t, map[string]bool{"open": true, "recent": true}, got)
}

// The projects a session worked in lately: events routed to a project in the
// window; old, unrouted and other sessions' events do not count.
func TestSessionProjects(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_room_session_projects")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	ctx := tenant.Set(context.Background(), "u1")
	now := utc.Now()
	recent, old := bson.NewObjectID(), bson.NewObjectID()
	add := func(session string, project *bson.ObjectID, at time.Time) {
		t.Helper()
		require.NoError(t, store.InsertEvent(ctx, &model.Event{
			TenantID: "u1", SessionID: session, HookEvent: "PostToolUse", ProjectID: project, ReceivedAt: at, Payload: bson.M{},
		}))
	}
	add("s", &recent, now.Add(-time.Hour))
	add("s", &recent, now.Add(-2*time.Hour))
	add("s", &old, now.Add(-48*time.Hour))
	add("s", nil, now.Add(-time.Hour))
	add("x", &old, now.Add(-time.Hour))

	ids, err := store.SessionProjects(ctx, "s", now.Add(-24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{recent}, ids)
}
