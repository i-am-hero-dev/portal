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

func TestDefaultStorage_WithAutoMergeAnywhere(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_run_defaults_automerge")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewDefaultStorage(ses)

	want := map[string]bson.ObjectID{"alice": bson.NewObjectID(), "bob": bson.NewObjectID()}
	for who, id := range want {
		ctx := tenant.Set(context.Background(), who)
		require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: who, ProjectID: id, ProjectKey: "ON", AutoMerge: true}))
		require.NoError(t, store.Put(ctx, &model.RunDefault{TenantID: who, ProjectID: bson.NewObjectID(), ProjectKey: "OFF"}))
	}
	rows, err := store.WithAutoMergeAnywhere(context.Background()) // the sweep has no tenant
	require.NoError(t, err)
	got := map[string]bson.ObjectID{}
	for _, r := range rows {
		got[r.TenantID] = r.ProjectID
	}
	assert.Len(t, rows, 2)
	assert.Equal(t, want, got)
}
