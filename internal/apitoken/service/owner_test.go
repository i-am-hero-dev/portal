package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// In a shared tenant a key is its maker's own: a second member cannot list,
// count or revoke it, while the maker still can, and a key made before shared
// tenants (no maker recorded) stays visible to the person whose tenant it is.
func TestKeys_InASharedTenantAreTheMakersOwn(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	as := func(user string) context.Context {
		return actor.WithPerson(tenant.Set(context.Background(), "shared1"), user)
	}

	tok, _, err := svc.Create(as("alice"), &apitoken.CreateInput{Name: "alices", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	assert.Equal(t, "alice", tok.UserID)

	mine, err := svc.List(as("alice"))
	require.NoError(t, err)
	assert.Len(t, mine, 1)

	theirs, err := svc.List(as("bob"))
	require.NoError(t, err)
	assert.Empty(t, theirs, "bob does not see alice's key")

	require.ErrorIs(t, svc.Revoke(as("bob"), tok.ID.Hex()), apitoken.ErrTokenNotFound, "bob cannot revoke it")
	require.NoError(t, svc.Revoke(as("alice"), tok.ID.Hex()))
	n, err := svc.CountRevoked(as("alice"))
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = svc.CountRevoked(as("bob"))
	require.NoError(t, err)
	assert.Zero(t, n, "bob does not count alice's revoked key")
}

// A key authenticates as its maker: a request with it carries the maker as
// the owner, so what the key creates and lists is the maker's.
func TestKey_RequestCarriesItsMaker(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	ctx := actor.WithPerson(tenant.Set(context.Background(), "shared1"), "alice")
	tok, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "k", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	assert.Equal(t, "alice", tok.Person())
	legacy := *tok
	legacy.UserID = ""
	legacy.TenantID = "alice"
	assert.Equal(t, "alice", legacy.Person(), "a key from before shared tenants is its tenant's person")
}
