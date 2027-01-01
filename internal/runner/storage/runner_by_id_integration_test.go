//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A session page names its machine by id: never that of another tenant.
func TestMongoStorage_FindByID_OwnTenantOnly(t *testing.T) {
	machines := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	alice := tenant.Set(context.Background(), "alice")
	r := &model.Runner{TenantID: "alice", Name: "mac", TokenHash: "h1", CreatedAt: utc.Now()}
	require.NoError(t, machines.Create(alice, r))
	got, err := machines.FindByID(alice, r.ID)
	require.NoError(t, err)
	require.Equal(t, "mac", got.Name)
	_, err = machines.FindByID(tenant.Set(context.Background(), "bob"), r.ID)
	require.ErrorIs(t, err, runner.ErrNotFound)
}
