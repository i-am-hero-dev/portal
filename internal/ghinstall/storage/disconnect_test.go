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
)

// The account of a person who left can be connected again by another member.
func TestDisconnect_FreesTheInstallation(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	ctx := context.Background()
	require.NoError(t, store.EnsureIndexes(ctx))
	save := func(tenantID, owner string, id int64) error {
		return store.Save(ctx, &ghinstall.Installation{TenantID: tenantID, OwnerID: owner, InstallationID: id, AccountLogin: "acme"})
	}
	require.NoError(t, save("team", "bob", 1))
	require.NoError(t, save("bob", "bob", 2))
	require.ErrorIs(t, save("team", "alice", 1), ghinstall.ErrAlreadyBound)

	n, err := store.Disconnect(ctx, "team", "bob")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	require.NoError(t, save("team", "alice", 1))
	kept, err := store.Find(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, "bob", kept.OwnerID, "his own tenant keeps its connection")
}
