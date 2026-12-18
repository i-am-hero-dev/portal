package ghinstall

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/tenant"
)

type memStore map[int64]*Installation

func (m memStore) Save(_ context.Context, in *Installation) error {
	m[in.InstallationID] = in
	return nil
}

func (m memStore) Tenants(_ context.Context, id int64) ([]string, error) {
	if in, ok := m[id]; ok {
		return []string{in.TenantID}, nil
	}
	return nil, nil
}

// fakeAPI: code "tggo" can access the personal and one org installation.
type fakeAPI struct{}

func (fakeAPI) UserInstallations(_ context.Context, code string) (string, []UserInstallation, error) {
	if code != "tggo" {
		return "", nil, ErrBadCode
	}
	return "tggo", []UserInstallation{
		{ID: 113912133, AccountLogin: "tggo", AccountType: "User", IsOwner: true},
		{ID: 200, AccountLogin: "acme-org", AccountType: "Organization", IsOwner: true},
		{ID: 300, AccountLogin: "big-org", AccountType: "Organization"}, // member, not admin
	}, nil
}

func TestService_Bind(t *testing.T) {
	store := memStore{}
	svc, err := New(store, fakeAPI{}, zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "t1")

	in, err := svc.Bind(ctx, 113912133, "tggo")
	require.NoError(t, err)
	assert.Equal(t, "t1", in.TenantID)
	assert.Equal(t, "tggo", in.BoundBy)
	got, err := svc.Tenants(ctx, 113912133)
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, got)

	org, err := svc.Bind(ctx, 200, "tggo")
	require.NoError(t, err, "an organisation installation the person can access")
	assert.Equal(t, "Organization", org.AccountType)

	_, err = svc.Bind(ctx, 999, "tggo")
	require.ErrorIs(t, err, ErrNoAccess, "someone else's installation")
	_, err = svc.Bind(ctx, 113912133, "stale")
	require.ErrorIs(t, err, ErrBadCode)

	noKey, err := New(store, nil, zap.NewNop())
	require.NoError(t, err)
	_, err = noKey.Bind(ctx, 1, "tggo")
	require.ErrorIs(t, err, ErrNotConfigured)

	none, err := svc.Tenants(ctx, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "a delivery without an installation reaches nobody")
	assert.Len(t, store, 2)
}

// TestService_Bind_RefusesAnotherTenant is the hijack case: an installation
// bound to tenant t1 cannot be taken over by t2, even by a person GitHub lists
// it for, and t1's binding is untouched.
func TestService_Bind_RefusesAnotherTenant(t *testing.T) {
	store := memStore{}
	svc, err := New(store, fakeAPI{}, zap.NewNop())
	require.NoError(t, err)

	_, err = svc.Bind(tenant.Set(context.Background(), "t1"), 113912133, "tggo")
	require.NoError(t, err)

	_, err = svc.Bind(tenant.Set(context.Background(), "t2"), 113912133, "tggo")
	require.ErrorIs(t, err, ErrAlreadyBound)
	got, err := svc.Tenants(context.Background(), 113912133)
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, got, "still bound to the first tenant")

	_, err = svc.Bind(tenant.Set(context.Background(), "t1"), 113912133, "tggo")
	require.NoError(t, err, "the owner tenant can bind again (refresh)")
}

// TestService_Bind_RequiresOwner: access to the installation is not enough;
// a member of an organisation who is not an admin cannot connect it.
func TestService_Bind_RequiresOwner(t *testing.T) {
	store := memStore{}
	svc, err := New(store, fakeAPI{}, zap.NewNop())
	require.NoError(t, err)

	_, err = svc.Bind(tenant.Set(context.Background(), "t1"), 300, "tggo")
	require.ErrorIs(t, err, ErrNotAdmin)
	assert.Empty(t, store)
}
