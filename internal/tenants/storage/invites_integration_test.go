//go:build integration

package storage_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Ten people press Join on one link at the same moment: one gets in.
func TestJoin_OneLinkLetsOnePersonIn(t *testing.T) {
	st, _ := open(t)
	ctx := context.Background()
	svc, err := service.New(st)
	require.NoError(t, err)
	owner := bson.NewObjectID()
	team, err := svc.CreateShared(ctx, owner.Hex(), "Team")
	require.NoError(t, err)
	token, _, err := svc.Invite(ctx, team, owner.Hex())
	require.NoError(t, err)

	var in atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			v, joinErr := svc.Join(ctx, token, bson.NewObjectID().Hex())
			if joinErr == nil && v.State == tenants.InviteOpen {
				in.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, in.Load())
	ids, err := svc.MemberIDs(ctx, team)
	require.NoError(t, err)
	require.Len(t, ids, 2, "the owner and one more")
}

// A link taken by a person whose membership was not written (the hub died in
// between) still works for them and for nobody else. After the join it is spent,
// also for a member who was removed from the tenant.
func TestTakeInvite_GoesOnForTheSamePersonUntilTheyJoined(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	svc, err := service.New(st)
	require.NoError(t, err)
	owner, bob, carol := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	team, err := svc.CreateShared(ctx, owner.Hex(), "Team")
	require.NoError(t, err)
	token, inv, err := svc.Invite(ctx, team, owner.Hex())
	require.NoError(t, err)

	require.NoError(t, st.TakeInvite(ctx, inv.ID, bob, utc.Now()))
	require.Equal(t, 404, errx.HTTPStatus(st.TakeInvite(ctx, inv.ID, carol, utc.Now())))
	v, err := svc.Join(ctx, token, carol.Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteUsed, v.State)
	v, err = svc.Join(ctx, token, bob.Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteOpen, v.State)
	v, err = svc.LookInvite(ctx, token, bob.Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteMember, v.State)

	_, err = ses.Collection("tenant_members").DeleteOne(ctx, bson.D{{Key: "userID", Value: bob}, {Key: "role", Value: model.RoleMember}})
	require.NoError(t, err)
	v, err = svc.Join(ctx, token, bob.Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteUsed, v.State, "a removed member does not come back by the old link")
	in, err := svc.IsMember(ctx, team, bob.Hex())
	require.NoError(t, err)
	require.False(t, in)
}

// The owner's own click does not use the link up; a second join keeps the role;
// only the hash of the token is stored; a used link cannot be cancelled.
func TestInvite_StoredAndListed(t *testing.T) {
	st, ses := open(t)
	ctx := context.Background()
	svc, err := service.New(st)
	require.NoError(t, err)
	owner, bob := bson.NewObjectID(), bson.NewObjectID()
	team, err := svc.CreateShared(ctx, owner.Hex(), "Team")
	require.NoError(t, err)
	tid, err := bson.ObjectIDFromHex(team)
	require.NoError(t, err)
	token, inv, err := svc.Invite(ctx, team, owner.Hex())
	require.NoError(t, err)
	require.Equal(t, 7*24*time.Hour, inv.ExpiresAt.Sub(inv.CreatedAt))

	v, err := svc.Join(ctx, token, owner.Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteMember, v.State)
	require.NoError(t, st.AddMember(ctx, tid, owner, utc.Now()))
	role, err := st.MemberRole(ctx, tid, owner)
	require.NoError(t, err)
	require.Equal(t, model.RoleOwner, role)

	raw, err := ses.Collection("tenant_invites").FindOne(ctx, bson.D{{Key: "_id", Value: inv.ID}}).Raw()
	require.NoError(t, err)
	require.NotContains(t, raw.String(), token)

	list, err := svc.Shared(ctx, owner.Hex())
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Len(t, list[0].Invites, 1)
	late, err := st.OpenInvites(ctx, []bson.ObjectID{tid}, inv.ExpiresAt)
	require.NoError(t, err)
	require.Empty(t, late, "an expired link is not open")

	_, err = svc.Join(ctx, token, bob.Hex())
	require.NoError(t, err)
	require.Equal(t, 404, errx.HTTPStatus(svc.CancelInvite(ctx, team, owner.Hex(), inv.ID.Hex())))
	list, err = svc.Shared(ctx, bob.Hex())
	require.NoError(t, err)
	require.Len(t, list[0].Members, 2)
	require.Empty(t, list[0].Invites, "a member does not get the links")

	token, inv, err = svc.Invite(ctx, team, owner.Hex())
	require.NoError(t, err)
	require.NoError(t, svc.CancelInvite(ctx, team, owner.Hex(), inv.ID.Hex()))
	v, err = svc.Join(ctx, token, bson.NewObjectID().Hex())
	require.NoError(t, err)
	require.Equal(t, tenants.InviteUnknown, v.State)
}
