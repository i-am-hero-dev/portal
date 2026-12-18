//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// ListByTask is read by the auto-merge and tier activities, which have no HTTP
// session: without a tenant it returns an error, not a panic.
func TestRunStorage_ListByTask_NoTenantIsRefused(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_run_list_notenant")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	assert.NotPanics(t, func() {
		runs, lerr := storage.NewRunStorage(ses).ListByTask(context.Background(), bson.NewObjectID(), 10)
		require.Error(t, lerr)
		assert.Nil(t, runs)
		assert.Equal(t, 401, errx.HTTPStatus(lerr))
	})
}
