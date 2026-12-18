//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// ListRoutes is read by the auto-merge activity, which has no HTTP session:
// without a tenant it returns an error, neither a panic nor every tenant's rules.
func TestRoutes_ListRoutes_NoTenantIsRefused(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_routes_list_notenant")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	assert.NotPanics(t, func() {
		routes, lerr := storage.NewMongoStorage(ses).ListRoutes(context.Background())
		require.Error(t, lerr)
		assert.Nil(t, routes)
		assert.Equal(t, 401, errx.HTTPStatus(lerr))
	})
}
