//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// TestTagHoldStorage_HoldResumeAndTenantIsolation checks that holding is
// idempotent, resuming deletes the hold, and tenants never see each other's.
func TestTagHoldStorage_HoldResumeAndTenantIsolation(t *testing.T) {
	s := gtd.NewTagHoldMongoStorage(dockermongo.PackageDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	a := tenant.Set(context.Background(), bson.NewObjectID().Hex())
	b := tenant.Set(context.Background(), bson.NewObjectID().Hex())

	require.NoError(t, s.SetHold(a, "office", true))
	require.NoError(t, s.SetHold(a, "office", true), "holding twice is idempotent")
	require.NoError(t, s.SetHold(a, "errands/hardware", true))

	held, err := s.OnHold(a)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"office", "errands/hardware"}, held)

	other, err := s.OnHold(b)
	require.NoError(t, err)
	assert.Empty(t, other)

	require.NoError(t, s.SetHold(a, "office", false))
	require.NoError(t, s.SetHold(a, "office", false), "resuming twice is idempotent")
	held, err = s.OnHold(a)
	require.NoError(t, err)
	assert.Equal(t, []string{"errands/hardware"}, held)
}
