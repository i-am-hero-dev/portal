//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// The waiter's list holds every tenant's runners that are not revoked.
func TestMongoStorage_FindAllActive_AcrossTenantsWithoutRevoked(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_runners_all")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	s := storage.NewMongoStorage(ses)
	ctx := context.Background()
	now := utc.Now()
	revoked := now
	for _, r := range []*model.Runner{
		{TenantID: "a", Name: "one", TokenHash: "h1", CreatedAt: now},
		{TenantID: "b", Name: "two", TokenHash: "h2", CreatedAt: now},
		{TenantID: "b", Name: "gone", TokenHash: "h3", CreatedAt: now, RevokedAt: &revoked},
	} {
		require.NoError(t, s.Create(ctx, r))
	}
	got, err := s.FindAllActive(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)
}
