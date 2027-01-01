//go:build integration

package storage_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/entitlements"
	tenantmodel "iamhero.dev/internal/tenants/model"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const builtAt = "0123456789abcdef0123456789abcdef01234567"

// seededTenants is the real registry over the seeded accounts.
func seededTenants(t *testing.T, ses *mg.Session) (*tenantservice.Service, *tenantstorage.Mongo) {
	t.Helper()
	ctx := context.Background()
	r := resetterOn(t, ses, nil)
	require.NoError(t, r.Reset(ctx))
	store := tenantstorage.New(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	owner, err := bson.ObjectIDFromHex(demomode.UserID)
	require.NoError(t, err)
	require.NoError(t, store.EnsurePersonal(ctx, owner, utc.Now()))
	require.NoError(t, r.SeedMember(ctx))
	require.NoError(t, r.SeedMember(ctx), "a second run changes nothing")
	svc, err := tenantservice.New(store)
	require.NoError(t, err)
	return svc, store
}

func TestSeedMember_SharesTheTenantAsAMember(t *testing.T) {
	ses := testSession(t)
	svc, store := seededTenants(t, ses)
	ctx := context.Background()
	tenantID, err := bson.ObjectIDFromHex(demomode.UserID)
	require.NoError(t, err)
	roles := map[string]tenantmodel.Role{}
	members, err := store.MembersOf(ctx, tenantID)
	require.NoError(t, err)
	for _, m := range members {
		roles[m.UserID.Hex()] = m.Role
	}
	assert.Equal(t, map[string]tenantmodel.Role{demomode.UserID: tenantmodel.RoleOwner, demomode.MemberID: tenantmodel.RoleMember}, roles)
	owner, err := svc.OwnerOf(ctx, demomode.UserID)
	require.NoError(t, err)
	assert.Equal(t, demomode.UserID, owner)
}

func TestQA_EachAccountHasItsOwnSession(t *testing.T) {
	ses := testSession(t)
	svc, _ := seededTenants(t, ses)
	s := siteOn(t, ses, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil), svc)
	who := func(ck *http.Cookie) (id demo.Identity) {
		r := s.do(t, http.MethodGet, "/qa/identity", ck)
		require.Equal(t, http.StatusOK, r.code, r.body)
		require.NoError(t, json.Unmarshal([]byte(r.body), &id))
		return id
	}
	owner := s.do(t, http.MethodPost, "/demo", nil)
	member := s.do(t, http.MethodPost, "/demo?as=member", nil)
	require.NotNil(t, owner.cookie)
	require.NotNil(t, member.cookie)
	assert.NotEqual(t, owner.cookie.Value, member.cookie.Value)
	assert.Equal(t, demo.Identity{Commit: builtAt, User: demomode.UserID, Role: "owner"}, who(owner.cookie))
	assert.Equal(t, demo.Identity{Commit: builtAt, User: demomode.MemberID, Role: "member"}, who(member.cookie))
	assert.Equal(t, "tenant="+demomode.UserID+" demo=yes", s.do(t, http.MethodGet, "/today", member.cookie).body, "the member works in the tenant of the owner")
	assert.Equal(t, http.StatusForbidden, s.do(t, http.MethodGet, "/settings/tokens", member.cookie).code)

	assert.Equal(t, http.StatusNotFound, s.do(t, http.MethodPost, "/demo?as=boss", nil).code, "an unknown account is not signed in as the owner")
	assert.Equal(t, http.StatusUnauthorized, s.do(t, http.MethodGet, "/qa/identity", nil).code)
}

func TestQA_ThePublicDemoHasOneAccount(t *testing.T) {
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
	seededTenants(t, s.ses)
	r := s.do(t, http.MethodPost, "/demo?as=member", nil)
	require.NotNil(t, r.cookie)
	recs, err := s.ses.Collection("user_sessions").CountDocuments(context.Background(), bson.D{{Key: "tenantID", Value: demomode.MemberID}})
	require.NoError(t, err)
	assert.Zero(t, recs, "as= means nothing there")
	assert.Equal(t, http.StatusNotFound, s.do(t, http.MethodGet, "/qa/identity", r.cookie).code)
}
