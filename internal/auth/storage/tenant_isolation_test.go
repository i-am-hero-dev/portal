package storage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func TestCrossTenantIsolation(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	// Create User A with tenant-a
	userA := &model.User{Email: "isolation-a@example.com", Tier: "free", TenantID: "tenant-a"}
	require.NoError(t, s.Create(ctx, userA))

	// Create User B with tenant-b
	userB := &model.User{Email: "isolation-b@example.com", Tier: "free", TenantID: "tenant-b"}
	require.NoError(t, s.Create(ctx, userB))

	// Tenant A can access own data
	ctxA := tenant.Set(ctx, "tenant-a")
	found, err := s.FindByIDWithTenant(ctxA, userA.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "isolation-a@example.com", found.Email)

	// Tenant A CANNOT access Tenant B's data — cross-tenant leakage impossible
	_, err = s.FindByIDWithTenant(ctxA, userB.IDHex())
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())

	// Tenant B can access own data
	ctxB := tenant.Set(ctx, "tenant-b")
	found, err = s.FindByIDWithTenant(ctxB, userB.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "isolation-b@example.com", found.Email)

	// Tenant B CANNOT access Tenant A's data
	_, err = s.FindByIDWithTenant(ctxB, userA.IDHex())
	require.Error(t, err)
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}
