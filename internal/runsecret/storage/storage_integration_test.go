//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runsecret/model"
	"iamhero.dev/internal/runsecret/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestStorage_PutReplacesListIsTenantScopedDeleteReportsMissing(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_run_secrets")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")
	project := bson.NewObjectID()
	r1, r2 := bson.NewObjectID(), bson.NewObjectID()

	put := func(blobs ...model.Sealed) {
		require.NoError(t, store.Put(u1, &model.Secret{ProjectID: project, Name: "KEY", Sealed: blobs, UpdatedAt: utc.Now()}))
	}
	put(model.Sealed{RunnerID: r1, KeyFP: "aa", Blob: []byte("one")}, model.Sealed{RunnerID: r2, KeyFP: "bb", Blob: []byte("two")})
	put(model.Sealed{RunnerID: r1, KeyFP: "aa", Blob: []byte("three")}) // re-entered: older blobs are gone

	list, err := store.List(u1, project)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "u1", list[0].TenantID)
	blob, ok := list[0].For(r1, "aa")
	require.True(t, ok)
	require.Equal(t, "three", string(blob))
	_, ok = list[0].For(r2, "bb")
	require.False(t, ok, "the blob of the earlier entry is gone")
	_, ok = list[0].For(r1, "other-key")
	require.False(t, ok, "a changed key does not match")

	other, err := store.List(u2, project)
	require.NoError(t, err)
	require.Empty(t, other, "another tenant sees nothing")
	byRunner, err := store.ListFor(context.Background(), "u1", project)
	require.NoError(t, err)
	require.Len(t, byRunner, 1)

	require.ErrorIs(t, store.Delete(u2, project, "KEY"), storage.ErrNotFound)
	require.NoError(t, store.Delete(u1, project, "KEY"))
	require.ErrorIs(t, store.Delete(u1, project, "KEY"), storage.ErrNotFound)
}
