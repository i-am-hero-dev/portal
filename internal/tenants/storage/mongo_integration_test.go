//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func open(t *testing.T) (*storage.Mongo, *mg.Session) {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_tenants")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
	st := storage.New(ses)
	require.NoError(t, st.EnsureIndexes(ctx))
	return st, ses
}

// The personal tenant has the user's id, is owned by the user and marked
// personal; the user is its owner member. A repeat, or many sign-ins racing,
// leave exactly one of each, and a role or name changed meanwhile stays.
func TestEnsurePersonal_OneTenantOneMembership_Idempotent(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	uid := bson.NewObjectID()
	now := utc.Now()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			require.NoError(t, st.EnsurePersonal(ctx, uid, now))
		}()
	}
	wg.Wait()

	tn, err := st.Get(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, uid, tn.ID)
	require.Equal(t, uid, tn.OwnerID)
	require.True(t, tn.Personal)
	require.Equal(t, model.PersonalName, tn.Name)
	require.Equal(t, uid.Hex(), tn.TenantID(), "the tenantID other documents already carry")

	members, err := st.MembersOf(ctx, uid)
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.Equal(t, model.RoleOwner, members[0].Role)
	require.Equal(t, uid, members[0].UserID)

	// A later change is not reset by another call.
	_, err = ses.Collection("tenants").UpdateOne(ctx, bson.D{{Key: "_id", Value: uid}}, bson.D{{Key: "$set", Value: bson.D{{Key: "name", Value: "Home"}}}})
	require.NoError(t, err)
	require.NoError(t, st.EnsurePersonal(ctx, uid, now.Add(time.Hour)))
	tn, err = st.Get(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, "Home", tn.Name)
	require.True(t, now.Truncate(time.Millisecond).Equal(tn.CreatedAt), "the first date stays")

	n, err := ses.Collection("tenants").CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

// The unique index stops a user from being a member of one tenant twice.
func TestMembers_UniquePerTenantAndUser(t *testing.T) {
	_, ses := open(t)
	ctx := context.Background()
	tid, uid := bson.NewObjectID(), bson.NewObjectID()
	doc := bson.D{{Key: "tenantID", Value: tid}, {Key: "userID", Value: uid}, {Key: "role", Value: "member"}}
	_, err := ses.Collection("tenant_members").InsertOne(ctx, doc)
	require.NoError(t, err)
	_, err = ses.Collection("tenant_members").InsertOne(ctx, bson.D{{Key: "tenantID", Value: tid}, {Key: "userID", Value: uid}, {Key: "role", Value: "owner"}})
	require.Error(t, err)
}

// A user's memberships list the personal tenant first, then the others;
// an unknown tenant is NotFound.
func TestMembershipsOf_PersonalFirst_UnknownIsNotFound(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	uid, shared := bson.NewObjectID(), bson.NewObjectID()
	now := utc.Now()
	// A shared tenant joined BEFORE the personal one is still listed after it.
	_, err := ses.Collection("tenant_members").InsertOne(ctx, bson.D{
		{Key: "tenantID", Value: shared}, {Key: "userID", Value: uid}, {Key: "role", Value: "member"}, {Key: "joinedAt", Value: now.Add(-time.Hour)}})
	require.NoError(t, err)
	require.NoError(t, st.EnsurePersonal(ctx, uid, now))

	list, err := st.MembershipsOf(ctx, uid)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, uid, list[0].TenantID, "personal first")
	require.Equal(t, shared, list[1].TenantID)
	require.Equal(t, model.RoleMember, list[1].Role)

	_, err = st.Get(ctx, bson.NewObjectID())
	require.Equal(t, 404, errx.HTTPStatus(err))
}

// MemberRole answers for members only, ByIDs returns the tenants that exist.
func TestMemberRole_And_ByIDs(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	uid, shared, stranger := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	now := utc.Now()
	require.NoError(t, st.EnsurePersonal(ctx, uid, now))
	_, err := ses.Collection("tenants").InsertOne(ctx, bson.D{{Key: "_id", Value: shared}, {Key: "name", Value: "Family"}, {Key: "ownerID", Value: stranger}})
	require.NoError(t, err)
	_, err = ses.Collection("tenant_members").InsertOne(ctx, bson.D{{Key: "tenantID", Value: shared}, {Key: "userID", Value: uid}, {Key: "role", Value: "member"}, {Key: "joinedAt", Value: now}})
	require.NoError(t, err)

	role, err := st.MemberRole(ctx, shared, uid)
	require.NoError(t, err)
	require.Equal(t, model.RoleMember, role)
	_, err = st.MemberRole(ctx, shared, stranger)
	require.Equal(t, 404, errx.HTTPStatus(err))
	_, err = st.MemberRole(ctx, bson.NewObjectID(), uid)
	require.Equal(t, 404, errx.HTTPStatus(err))

	got, err := st.ByIDs(ctx, []bson.ObjectID{uid, shared, bson.NewObjectID()})
	require.NoError(t, err)
	require.Len(t, got, 2)
	none, err := st.ByIDs(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, none)
}

// A user owns their personal tenant and the shared ones made by them, not those
// they only joined.
func TestOwnedBy_PersonalAndShared(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	alice, bob, team := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, st.EnsurePersonal(ctx, alice, utc.Now()))
	require.NoError(t, st.EnsurePersonal(ctx, bob, utc.Now()))
	_, err := ses.Collection("tenants").InsertOne(ctx, model.Tenant{ID: team, Name: "Team", OwnerID: alice, CreatedAt: utc.Now()})
	require.NoError(t, err)
	_, err = ses.Collection("tenant_members").InsertOne(ctx, model.Member{ID: bson.NewObjectID(), TenantID: team, UserID: bob, Role: model.RoleMember, JoinedAt: utc.Now()})
	require.NoError(t, err)

	got, err := st.OwnedBy(ctx, alice)
	require.NoError(t, err)
	require.ElementsMatch(t, []bson.ObjectID{alice, team}, got)
	got, err = st.OwnedBy(ctx, bob)
	require.NoError(t, err)
	require.Equal(t, []bson.ObjectID{bob}, got)
}
