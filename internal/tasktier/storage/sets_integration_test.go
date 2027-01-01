//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func newStores(t *testing.T) (context.Context, *storage.SetStorage, *storage.ReadStorage) {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_tasktier_sets")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := tenant.Set(context.Background(), "tenant-a")
	sets, reads := storage.NewSetStorage(ses), storage.NewReadStorage(ses)
	require.NoError(t, sets.EnsureIndexes(ctx))
	require.NoError(t, reads.EnsureIndexes(ctx))
	return ctx, sets, reads
}

func TestSetStorage_CreateUserIfAbsentKeepsTheFirst(t *testing.T) {
	ctx, sets, _ := newStores(t)
	for _, name := range []string{"first", "second"} {
		row, err := sets.CreateUserIfAbsent(ctx, tasktier.Set{{Name: name}})
		require.NoError(t, err)
		assert.Equal(t, []string{"first"}, row.Tiers.Names(), name)
	}
}

func TestSetStorage_ClearProjectSetKeepsTheGates(t *testing.T) {
	ctx, sets, _ := newStores(t)
	pid := bson.NewObjectID()
	require.NoError(t, sets.SetGates(ctx, pid, true))
	require.NoError(t, sets.PutProjectSet(ctx, pid, tasktier.Set{{Name: "own"}}))
	require.NoError(t, sets.ClearProjectSet(ctx, pid))
	row, err := sets.Project(ctx, pid)
	require.NoError(t, err)
	assert.Empty(t, row.Tiers)
	assert.True(t, row.Gates)
}

// Reactions come back as they were written from all three places that hold a set.
func TestStorage_ReactionsReadBackTheSame(t *testing.T) {
	ctx, sets, reads := newStores(t)
	want, issues := tasktier.ParseYAML([]byte("tiers:\n  - name: infra\n    reactions:\n      - review: codex\n        holds: merge\n      - review: check\n"))
	require.Empty(t, issues)
	pid := bson.NewObjectID()
	require.NoError(t, sets.PutUser(ctx, want))
	require.NoError(t, sets.PutProjectSet(ctx, pid, want))
	stored, err := reads.Replace(ctx, nil, &tasktier.RepoRead{
		TenantID: "tenant-a", ProjectID: pid, Repo: "acme/app", CheckedAt: utc.Now(), State: tasktier.ReadOK,
		LastValid: &tasktier.ValidRead{Repo: "acme/app", Tiers: want, Version: want.Version()},
	})
	require.NoError(t, err)
	require.True(t, stored)

	user, err := sets.User(ctx)
	require.NoError(t, err)
	project, err := sets.Project(ctx, pid)
	require.NoError(t, err)
	read, err := reads.Get(ctx, pid)
	require.NoError(t, err)
	for _, got := range []tasktier.Set{user.Tiers, project.Tiers, read.LastValid.Tiers} {
		assert.Equal(t, want[0].Reactions, got[0].Reactions)
		assert.Equal(t, want.Version(), got.Version())
	}
}

// A list render relies on each batch read being one command, however many projects it names.
func TestStorage_BatchReadsAreOneCommand(t *testing.T) {
	ctx, sets, reads := newStores(t)
	for _, n := range []int{3, 30} {
		ids := make([]bson.ObjectID, n)
		for i := range ids {
			ids[i] = bson.NewObjectID()
			require.NoError(t, sets.SetGates(ctx, ids[i], true))
			_, err := reads.Replace(ctx, nil, &tasktier.RepoRead{TenantID: "tenant-a", ProjectID: ids[i], Repo: "o/r", CheckedAt: utc.Now()})
			require.NoError(t, err)
		}
		counted, stats := mg.WithOpStats(ctx)
		rows, err := sets.Projects(counted, ids)
		require.NoError(t, err)
		assert.Len(t, rows, n)
		assert.Equal(t, int64(1), stats.Ops())
		caches, err := reads.GetMany(counted, ids)
		require.NoError(t, err)
		assert.Len(t, caches, n)
		assert.Equal(t, int64(2), stats.Ops())
	}
}
