//go:build integration

package storage_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// From the one write on the person is no member for any reader; their row stays
// for the cleanup, and until it is gone nobody can add them again.
func TestEndMembership(t *testing.T) {
	st, _ := open(t)
	svc, err := service.New(st)
	require.NoError(t, err)
	ctx := t.Context()
	alice, bob := bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, svc.EnsurePersonal(ctx, bob.Hex()))
	id, err := svc.CreateShared(ctx, alice.Hex(), "Team")
	require.NoError(t, err)
	team, err := bson.ObjectIDFromHex(id)
	require.NoError(t, err)
	require.NoError(t, st.AddMember(ctx, team, bob, utc.Now()))

	_, err = st.LeavingOne(ctx, team, bob)
	require.Equal(t, 404, errx.HTTPStatus(err), "a member is not leaving")
	require.Equal(t, 404, errx.HTTPStatus(st.EndMembership(ctx, team, alice, alice, utc.Now())), "never the owner's")
	require.Equal(t, 404, errx.HTTPStatus(st.EndMembership(ctx, bob, bob, bob, utc.Now())), "never the personal one")

	require.NoError(t, svc.Leave(ctx, id, bob.Hex()))
	in, err := svc.IsMember(ctx, id, bob.Hex())
	require.NoError(t, err)
	require.False(t, in)
	ids, err := svc.MemberIDs(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{alice.Hex()}, ids)
	choices, err := svc.Choices(ctx, bob.Hex())
	require.NoError(t, err)
	require.Len(t, choices, 1)
	require.True(t, choices[0].Personal)
	shared, err := svc.Shared(ctx, alice.Hex())
	require.NoError(t, err)
	require.Len(t, shared[0].Members, 1)
	require.Equal(t, 404, errx.HTTPStatus(svc.Remove(ctx, id, alice.Hex(), bob.Hex())), "a second time")

	list, err := st.Leaving(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, bob, list[0].UserID)
	require.Equal(t, bob, *list[0].LeftBy)
	require.Equal(t, 409, errx.HTTPStatus(st.AddMember(ctx, team, bob, utc.Now())), "not before the cleanup")

	require.NoError(t, st.Forget(ctx, list[0].ID))
	require.NoError(t, st.AddMember(ctx, team, bob, utc.Now()))
	role, err := st.MemberRole(ctx, team, bob)
	require.NoError(t, err)
	require.Equal(t, model.RoleMember, role)
	now, err := st.MembersOf(ctx, team)
	require.NoError(t, err)
	require.NoError(t, st.Forget(ctx, now[1].ID), "a late cleanup")
	in, err = svc.IsMember(ctx, id, bob.Hex())
	require.NoError(t, err)
	require.True(t, in, "never takes a new membership away")
}

// A person who comes back presses Join too early: the link stays theirs and
// works after the cleanup.
func TestJoin_WhileStillLeaving(t *testing.T) {
	tm := newTeam(t)
	ctx := t.Context()
	team, err := bson.ObjectIDFromHex(tm.id)
	require.NoError(t, err)
	bob := bson.NewObjectID()
	require.NoError(t, tm.st.AddMember(ctx, team, bob, utc.Now()))
	require.NoError(t, tm.svc.Leave(ctx, tm.id, bob.Hex()))
	token, _, err := tm.svc.Invite(ctx, tm.id, tm.owner)
	require.NoError(t, err)

	_, err = tm.svc.Join(ctx, token, bob.Hex())
	require.Equal(t, 409, errx.HTTPStatus(err))
	row, err := tm.st.LeavingOne(ctx, team, bob)
	require.NoError(t, err)
	require.NoError(t, tm.st.Forget(ctx, row.ID))
	_, err = tm.svc.Join(ctx, token, bob.Hex())
	require.NoError(t, err)
	in, err := tm.svc.IsMember(ctx, tm.id, bob.Hex())
	require.NoError(t, err)
	require.True(t, in)
}

// The person leaves and the owner removes them at the same moment.
func TestEndMembership_Once(t *testing.T) {
	tm := newTeam(t)
	team, err := bson.ObjectIDFromHex(tm.id)
	require.NoError(t, err)
	for range 50 {
		bob := bson.NewObjectID()
		require.NoError(t, tm.st.AddMember(t.Context(), team, bob, utc.Now()))
		var wg sync.WaitGroup
		var ok atomic.Int32
		for range 6 {
			wg.Go(func() {
				if tm.st.EndMembership(t.Context(), team, bob, bob, utc.Now()) == nil {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		require.EqualValues(t, 1, ok.Load())
	}
}
