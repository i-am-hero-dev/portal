package storage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/actor"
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

	// A user document carries the user's own id as its tenant.
	require.NoError(t, s.SetTenantID(ctx, userA.ID, userA.IDHex()))
	require.NoError(t, s.SetTenantID(ctx, userB.ID, userB.IDHex()))

	// Tenant A can access own data
	ctxA := tenant.Set(ctx, userA.IDHex())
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
	ctxB := tenant.Set(ctx, userB.IDHex())
	found, err = s.FindByIDWithTenant(ctxB, userB.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "isolation-b@example.com", found.Email)

	// Tenant B CANNOT access Tenant A's data
	_, err = s.FindByIDWithTenant(ctxB, userA.IDHex())
	require.Error(t, err)
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

// Inside a shared tenant the request's tenant is not the user's id, yet the
// person still reads and updates their own profile, and still cannot reach
// another person's.
func TestProfile_InASharedTenant_IsStillTheOwnPersons(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	a := &model.User{Email: "shared-a@example.com", Tier: "free"}
	b := &model.User{Email: "shared-b@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, a))
	require.NoError(t, s.Create(ctx, b))
	require.NoError(t, s.SetTenantID(ctx, a.ID, a.IDHex()))
	require.NoError(t, s.SetTenantID(ctx, b.ID, b.IDHex()))

	asA := actor.WithPerson(tenant.Set(ctx, "shared-tenant-id"), a.IDHex())
	got, err := s.FindByIDWithTenant(asA, a.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "shared-a@example.com", got.Email)
	theme := "dark"
	require.NoError(t, s.UpdateProfile(asA, a.IDHex(), model.ProfileUpdate{Theme: &theme}))

	_, err = s.FindByIDWithTenant(asA, b.IDHex())
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindNotFound, de.Kind(), "a member cannot read another member's profile")
	require.Error(t, s.UpdateProfile(asA, b.IDHex(), model.ProfileUpdate{Theme: &theme}))
}
