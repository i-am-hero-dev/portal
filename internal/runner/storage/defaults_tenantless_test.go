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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// ForProject is called by the tier code in the waiter, which has no HTTP
// session: without a tenant it returns an error, not a panic and not another
// tenant's row.
func TestDefaultStorage_ForProject_NoTenantIsRefused(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_run_defaults_notenant")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewDefaultStorage(ses)

	pid := bson.NewObjectID()
	u1 := tenant.Set(context.Background(), "u1")
	require.NoError(t, store.Put(u1, &model.RunDefault{TenantID: "u1", ProjectID: pid, ProjectKey: "P", DefaultRepo: "o/r"}))
	got, err := store.ForProject(u1, pid)
	require.NoError(t, err)
	assert.Equal(t, "o/r", got.DefaultRepo)

	assert.NotPanics(t, func() {
		got, err = store.ForProject(context.Background(), pid)
	})
	require.Error(t, err)
	assert.Nil(t, got)
	assert.Equal(t, 401, errx.HTTPStatus(err))
}
