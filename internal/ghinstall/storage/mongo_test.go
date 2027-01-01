//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/ghinstall/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestMongo_SaveAndTenants(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_ghinstall")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	ctx := context.Background()
	require.NoError(t, store.EnsureIndexes(ctx))

	require.NoError(t, store.Save(ctx, &ghinstall.Installation{TenantID: "t1", InstallationID: 7, BoundAt: utc.Now()}))
	got, err := store.Tenants(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, got)

	// The same tenant can save again (refresh)...
	require.NoError(t, store.Save(ctx, &ghinstall.Installation{TenantID: "t1", InstallationID: 7, AccountLogin: "x", BoundAt: utc.Now()}))
	// ...but another tenant can never take the installation over.
	err = store.Save(ctx, &ghinstall.Installation{TenantID: "t2", InstallationID: 7, BoundAt: utc.Now()})
	require.ErrorIs(t, err, ghinstall.ErrAlreadyBound)
	got, err = store.Tenants(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, got)

	require.NoError(t, store.Save(ctx, &ghinstall.Installation{TenantID: "shared", OwnerID: "alice", InstallationID: 9}))
	require.ErrorIs(t, store.Save(ctx, &ghinstall.Installation{TenantID: "shared", OwnerID: "bob", InstallationID: 9}), ghinstall.ErrAlreadyBound)
	require.NoError(t, store.Save(ctx, &ghinstall.Installation{TenantID: "shared", OwnerID: "alice", InstallationID: 9, AccountLogin: "org"}))
	got, err = store.Tenants(ctx, 9)
	require.NoError(t, err)
	assert.Equal(t, []string{"shared"}, got, "delivery stays scoped to the workspace")

	accounts, err := store.AccountsOf(ctx, "shared", "alice")
	require.NoError(t, err)
	assert.Equal(t, []string{"org"}, accounts)
	accounts, err = store.AccountsOf(ctx, "shared", "bob")
	require.NoError(t, err)
	assert.Empty(t, accounts)

	in, err := store.Find(ctx, 9)
	require.NoError(t, err)
	assert.Equal(t, "alice", in.OwnerID)
	in, err = store.Find(ctx, 8)
	require.NoError(t, err)
	assert.Nil(t, in)

	given := &ghinstall.Installation{TenantID: "t1", InstallationID: 7}
	require.NoError(t, store.Save(ctx, given))
	assert.Empty(t, given.OwnerID, "the caller's value is left as it was")
	in, err = store.Find(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, "t1", in.OwnerID)

	none, err := store.Tenants(ctx, 8)
	require.NoError(t, err)
	assert.Empty(t, none)
}
