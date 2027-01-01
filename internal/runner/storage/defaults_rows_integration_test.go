//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func defaultRows(t *testing.T) (context.Context, *storage.DefaultStorage) {
	t.Helper()
	store := storage.NewDefaultStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	return tenant.Set(context.Background(), "team"), store
}

// A write holds only over the row as it was read.
func TestDefaultStorage_WritesOnlyOverTheRowThatWasRead(t *testing.T) {
	ctx, store := defaultRows(t)
	pid := bson.NewObjectID()
	row := func() *model.RunDefault {
		return &model.RunDefault{TenantID: "team", ProjectID: pid, ProjectKey: "DEMO", Mode: model.ModeAuto}
	}
	require.NoError(t, store.Replace(ctx, row(), nil))
	require.ErrorIs(t, store.Replace(ctx, row(), nil), storage.ErrDefaultChanged, "two first saves")
	first, err := store.ForProject(ctx, pid)
	require.NoError(t, err)
	require.NoError(t, store.Replace(ctx, row(), first))
	require.ErrorIs(t, store.Replace(ctx, row(), first), storage.ErrDefaultChanged)
	require.ErrorIs(t, store.Delete(ctx, first), storage.ErrDefaultChanged)

	// A row from before rows had a revision can be saved over and removed.
	old := row()
	require.NoError(t, store.Put(ctx, old))
	read, err := store.ForProject(ctx, pid)
	require.NoError(t, err)
	require.True(t, read.Rev.IsZero())
	require.NoError(t, store.Replace(ctx, row(), read))
	require.NoError(t, store.Put(ctx, old))
	require.NoError(t, store.Delete(ctx, old))
	_, err = store.ForProject(ctx, pid)
	require.ErrorIs(t, err, storage.ErrNoRunDefault)
}

// Each person's own ticks open their own GitHub connection, repo by repo.
func TestDefaultStorage_LendsGitHub(t *testing.T) {
	ctx, store := defaultRows(t)
	pid := bson.NewObjectID()
	require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: "team", ProjectID: pid, ProjectKey: "DEMO", Members: map[string]model.OwnDefaults{"alice": {LendRepos: []string{"acme/app"}}}}))
	for _, c := range []struct {
		person, repo string
		project      bson.ObjectID
		want         bool
	}{
		{"alice", "acme/App", pid, true},
		{"alice", "acme/payroll", pid, false},
		{"bob", "acme/app", pid, false},
		{"alice", "acme/app", bson.NewObjectID(), false},
	} {
		got, err := store.LendsGitHub(context.Background(), "team", c.person, c.project, c.repo)
		require.NoError(t, err)
		assert.Equal(t, c.want, got, "%+v", c)
	}
}

// The list of a tenant has every saved row with what its members keep for themselves.
func TestDefaultStorage_ListsWhatWasSaved(t *testing.T) {
	ctx, store := defaultRows(t)
	row := &model.RunDefault{
		TenantID: "team", ProjectID: bson.NewObjectID(), ProjectKey: "DEMO", Mode: model.ModeAuto,
		Members: map[string]model.OwnDefaults{"bob": {Danger: true, ApprovalRules: []string{"Read"}, LendRepos: []string{"acme/app"}}},
	}
	require.NoError(t, store.Put(ctx, row))
	got, err := store.List(ctx)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []any{row.ProjectID, "DEMO", model.ModeAuto, row.Members}, []any{got[0].ProjectID, got[0].ProjectKey, got[0].Mode, got[0].Members})
	others, err := store.List(tenant.Set(context.Background(), "other"))
	require.NoError(t, err)
	assert.Empty(t, others, "another tenant")
	require.NoError(t, store.Delete(ctx, got[0]))
	got, err = store.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, got, "removed")
}

// The batch read gives the tenant's rows of the asked projects, and nobody else's.
func TestDefaultStorage_ForProjects(t *testing.T) {
	ctx, store := defaultRows(t)
	with, without := bson.NewObjectID(), bson.NewObjectID()
	other := tenant.Set(context.Background(), "other")
	require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: "team", ProjectID: with, DefaultRepo: "acme/app"}))
	require.NoError(t, store.Put(other, &model.RunDefault{TenantID: "other", ProjectID: with, DefaultRepo: "acme/other"}))
	require.NoError(t, store.Put(other, &model.RunDefault{TenantID: "other", ProjectID: without, DefaultRepo: "acme/other"}))

	got, err := store.ForProjects(ctx, []bson.ObjectID{with, without})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "acme/app", got[with].DefaultRepo)
	_, err = store.ForProjects(context.Background(), []bson.ObjectID{with})
	require.Error(t, err, "no tenant, no read")
}
