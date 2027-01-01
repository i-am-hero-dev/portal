//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func entry(tenantID, project, title string, at time.Time) *model.Entry {
	return &model.Entry{ID: bson.NewObjectID(), TenantID: tenantID, ProjectKey: project, Kind: model.KindNote, Title: title, CreatedAt: at}
}

// The feed pages newest first by (createdAt, _id), filters combine, the
// search text is matched literally, tenants and projects are separate, and an
// import key is stored once.
func TestWALStorage_FeedFiltersPagingAndImportKey(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_wal")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "indexes are idempotent")

	ctx := tenant.Set(context.Background(), "t1")
	base := utc.Now().Truncate(time.Millisecond)
	all := make([]*model.Entry, 0, 5)
	for i, title := range []string{"a", "b", "c", "d", "e"} {
		e := entry("t1", "HERO", title, base.Add(time.Duration(i/2)*time.Millisecond)) // pairs share a millisecond
		if i == 1 {
			e.TaskKeys, e.Kind, e.Body, e.Session = []string{"HERO-7"}, model.KindDecision, "100% sure (maybe)", "s1"
		}
		inserted, insErr := store.Insert(ctx, e)
		require.NoError(t, insErr)
		require.True(t, inserted)
		all = append(all, e)
	}
	_, err = store.Insert(tenant.Set(context.Background(), "t2"), entry("t2", "HERO", "other tenant", base))
	require.NoError(t, err)
	_, err = store.Insert(ctx, entry("t1", "DEMO", "other project", base))
	require.NoError(t, err)

	titles := func(es []model.Entry) (out []string) {
		for _, e := range es {
			out = append(out, e.Title)
		}
		return out
	}
	got, err := store.Find(ctx, &wal.Filter{ProjectKey: "HERO", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, []string{"e", "d", "c", "b", "a"}, titles(got), "newest first, tie broken by id")

	page2, err := store.Find(ctx, &wal.Filter{ProjectKey: "HERO", Limit: 10, BeforeID: all[3].ID, BeforeAt: all[3].CreatedAt})
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "b", "a"}, titles(page2), "paging neither skips nor repeats within a millisecond")

	for name, f := range map[string]wal.Filter{
		"task":    {TaskKey: "HERO-7"},
		"kind":    {Kind: model.KindDecision},
		"query":   {Query: "100% SURE (MAYBE"},
		"session": {Session: "s1"},
		"since":   {Since: base.Add(-time.Hour), Kind: model.KindDecision},
	} {
		f.ProjectKey, f.Limit = "HERO", 10
		hit, findErr := store.Find(ctx, &f)
		require.NoError(t, findErr, name)
		assert.Equal(t, []string{"b"}, titles(hit), name)
	}
	got, err = store.Find(ctx, &wal.Filter{ProjectKey: "HERO", Limit: 10, Query: ".*"})
	require.NoError(t, err)
	assert.Empty(t, got, "the search text is not a pattern")

	imp := entry("t1", "HERO", "imported", base)
	imp.ImportKey = "k1"
	ok, err := store.Insert(ctx, imp)
	require.NoError(t, err)
	assert.True(t, ok)
	again := entry("t1", "HERO", "imported", base)
	again.ImportKey = "k1"
	ok, err = store.Insert(ctx, again)
	require.NoError(t, err)
	assert.False(t, ok, "the same import key is stored once")
}
