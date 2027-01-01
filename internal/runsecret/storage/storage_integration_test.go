//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runsecret/model"
	"iamhero.dev/internal/runsecret/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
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
	ses := container.Session("test_run_secrets")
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
	byRunner, err := store.ListFor(context.Background(), "u1", "u1", project)
	require.NoError(t, err)
	require.Len(t, byRunner, 1)

	require.ErrorIs(t, store.Delete(u2, project, "KEY"), storage.ErrNotFound)
	require.NoError(t, store.Delete(u1, project, "KEY"))
	require.ErrorIs(t, store.Delete(u1, project, "KEY"), storage.ErrNotFound)
}

// In a shared tenant every member keeps their own secret under a name: setting
// or removing one leaves the others, and a runner gets only its owner's.
func TestStorage_SharedTenantSecretIsItsOwners(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_run_secrets_team")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	bg := context.Background()
	coll := ses.Collection("run_secrets")
	_, err = coll.Indexes().CreateOne(bg, mongo.IndexModel{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true)})
	require.NoError(t, err)
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(bg), "the index of one secret per name gives way")

	project := bson.NewObjectID()
	as := func(tid, who string) context.Context { return actor.WithOwner(tenant.Set(bg, tid), who) }
	put := func(tid, who, value string) {
		require.NoError(t, store.Put(as(tid, who), &model.Secret{ProjectID: project, Name: "KEY", Sealed: []model.Sealed{{KeyFP: "aa", Blob: []byte(value)}}, UpdatedAt: utc.Now()}))
	}
	value := func(tid, who string) string {
		list, lerr := store.ListFor(bg, tid, who, project)
		require.NoError(t, lerr)
		if len(list) == 0 {
			return ""
		}
		require.Len(t, list, 1)
		return string(list[0].Sealed[0].Blob)
	}
	put("team", "alice", "a")
	require.Empty(t, value("team", "bob"))
	require.ErrorIs(t, store.Delete(as("team", "bob"), project, "KEY"), storage.ErrNotFound)
	put("team", "bob", "b")
	require.Equal(t, "a", value("team", "alice"))
	require.Equal(t, "b", value("team", "bob"))
	require.NoError(t, store.Delete(as("team", "bob"), project, "KEY"))
	require.Equal(t, "a", value("team", "alice"))

	// A secret from before shared tenants has no owner: it is the person's
	// whose tenant it is, and entering it again replaces it.
	_, err = coll.InsertOne(bg, bson.D{{Key: "tenantID", Value: "alice"}, {Key: "projectID", Value: project}, {Key: "name", Value: "KEY"}, {Key: "sealed", Value: bson.A{bson.D{{Key: "keyFP", Value: "aa"}, {Key: "blob", Value: []byte("old")}}}}})
	require.NoError(t, err)
	require.Equal(t, "old", value("alice", "alice"))
	put("alice", "alice", "new")
	require.Equal(t, "new", value("alice", "alice"))
}
