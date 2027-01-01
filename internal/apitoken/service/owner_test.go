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
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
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
	require.ErrorIs(t, svc.Revoke(as("alice"), tok.ID.Hex()), apitoken.ErrAlreadyRevoked)
	require.ErrorIs(t, svc.Revoke(as("bob"), tok.ID.Hex()), apitoken.ErrTokenNotFound, "bob learns nothing about it")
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

type tenantOwner string

func (o tenantOwner) OwnerOf(context.Context, string) (string, error) { return string(o), nil }

// The owner of a shared tenant sees that members' keys exist and revokes one;
// a member, a key of the owner and an area-limited sign-in cannot.
func TestMemberKeys_OnlyTheTenantsOwnerRevokes(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	svc.SetTenantOwners(tenantOwner("alice"))
	team := tenant.Set(context.Background(), "team")
	as := func(user string) context.Context { return actor.WithPerson(team, user) }
	key := func(user, purpose string) string {
		tok, _, cerr := svc.Create(as(user), &apitoken.CreateInput{Name: user + "-laptop", Scopes: []string{"tasks:read"}, Purpose: purpose})
		require.NoError(t, cerr)
		return tok.ID.Hex()
	}
	own, bobs, computer, turn := key("alice", ""), key("bob", ""), key("bob", apitoken.PurposeComputer), key("bob", apitoken.PurposeAssistant)

	list, err := svc.MemberKeys(as("alice"))
	require.NoError(t, err)
	ids := make([]string, 0, len(list))
	for _, k := range list {
		ids = append(ids, k.ID.Hex())
		assert.Equal(t, "bob", k.PersonID)
		assert.Equal(t, k.ID.Hex() == computer, k.Computer)
	}
	assert.ElementsMatch(t, []string{bobs, computer}, ids)

	for name, ctx := range map[string]context.Context{
		"member":       as("carol"),
		"owner's key":  actor.WithOwner(team, "alice"),
		"area limited": areascope.With(as("alice"), &areascope.Scope{Areas: []string{"Work"}}),
	} {
		list, err = svc.MemberKeys(ctx)
		require.NoError(t, err, name)
		assert.Empty(t, list, name)
		require.ErrorIs(t, svc.RevokeMemberKey(ctx, bobs), apitoken.ErrTokenNotFound, name)
	}
	require.ErrorIs(t, svc.RevokeMemberKey(as("alice"), own), apitoken.ErrTokenNotFound, "their own goes the usual way")
	require.ErrorIs(t, svc.RevokeMemberKey(as("alice"), turn), apitoken.ErrTokenNotFound)
	require.NoError(t, svc.RevokeMemberKey(as("alice"), bobs))
	require.ErrorIs(t, svc.RevokeMemberKey(as("alice"), bobs), apitoken.ErrMemberKeyGone, "a second time")
	left, err := svc.List(as("bob"))
	require.NoError(t, err)
	assert.Len(t, left, 2)
}

// "Revoke unused" is about the person's own keys.
func TestRevokeStale_LeavesOtherMembersKeys(t *testing.T) {
	store := testutil.NewMemStore()
	svc, err := service.New(store, zap.NewNop())
	require.NoError(t, err)
	as := func(user string) context.Context {
		return actor.WithPerson(tenant.Set(context.Background(), "team"), user)
	}
	for _, who := range []string{"alice", "bob"} {
		tok, _, cerr := svc.Create(as(who), &apitoken.CreateInput{Name: "old", Scopes: []string{"tasks:read"}})
		require.NoError(t, cerr)
		store.Tokens[tok.ID].CreatedAt = utc.Now().Add(-2 * apitoken.StaleAfter)
	}
	n, err := svc.RevokeStale(as("alice"))
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	left, err := svc.List(as("bob"))
	require.NoError(t, err)
	assert.Len(t, left, 1)
}
