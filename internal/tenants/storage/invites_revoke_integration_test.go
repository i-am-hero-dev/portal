//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// dying is the storage of a hub that stops while a person joins: the write
// number stopAt (1 take, 2 membership, 3 close) and all after it never happen.
// between runs right before each write.
type dying struct {
	*storage.Mongo
	stopAt  int
	between func(write int)
}

var errStopped = errors.New("the hub stopped")

func (d *dying) step(write int) error {
	if d.between != nil {
		d.between(write)
	}
	if d.stopAt != 0 && write >= d.stopAt {
		return errStopped
	}
	return nil
}

func (d *dying) TakeInvite(ctx context.Context, id, userID bson.ObjectID, now time.Time) error {
	if err := d.step(1); err != nil {
		return err
	}
	return d.Mongo.TakeInvite(ctx, id, userID, now)
}

func (d *dying) AddMember(ctx context.Context, tenantID, userID bson.ObjectID, now time.Time) error {
	if err := d.step(2); err != nil {
		return err
	}
	return d.Mongo.AddMember(ctx, tenantID, userID, now)
}

func (d *dying) CloseInvite(ctx context.Context, id bson.ObjectID, now time.Time) error {
	if err := d.step(3); err != nil {
		return err
	}
	return d.Mongo.CloseInvite(ctx, id, now)
}

// team is a shared tenant with its owner, and the service of a healthy hub.
type team struct {
	t         *testing.T
	st        *storage.Mongo
	svc       *service.Service
	id, owner string
}

func newTeam(t *testing.T) *team {
	t.Helper()
	st, _ := open(t)
	svc, err := service.New(st)
	require.NoError(t, err)
	owner := bson.NewObjectID().Hex()
	id, err := svc.CreateShared(context.Background(), owner, "Team")
	require.NoError(t, err)
	return &team{t: t, st: st, svc: svc, id: id, owner: owner}
}

func (m *team) invite() (token, id string) {
	m.t.Helper()
	token, inv, err := m.svc.Invite(context.Background(), m.id, m.owner)
	require.NoError(m.t, err)
	return token, inv.ID.Hex()
}

func (m *team) revoke(id string) error {
	return m.svc.CancelInvite(context.Background(), m.id, m.owner, id)
}

func (m *team) has(user string) bool {
	m.t.Helper()
	in, err := m.svc.IsMember(context.Background(), m.id, user)
	require.NoError(m.t, err)
	return in
}

// The hub stops at any write of a join, and the owner revokes the link at any
// moment before or after that. A revoke that succeeded means the person is not a
// member and cannot become one; one that was refused means they are, or become
// one by pressing Join again. Nothing has to be cleaned up.
func TestJoin_TheHubStopsAndTheOwnerRevokes(t *testing.T) {
	ctx := context.Background()
	m := newTeam(t)
	const never = 0
	for stopAt := never; stopAt <= 3; stopAt++ {
		for revokeBefore := 1; revokeBefore <= 4; revokeBefore++ { // 4 = after the restart
			bob := bson.NewObjectID().Hex()
			token, id := m.invite()
			var revokeErr error
			hub, err := service.New(&dying{Mongo: m.st, stopAt: stopAt, between: func(write int) {
				if write == revokeBefore {
					revokeErr = m.revoke(id)
				}
			}})
			require.NoError(t, err)
			_, joinErr := hub.Join(ctx, token, bob)
			if joinErr != nil {
				require.ErrorIs(t, joinErr, errStopped)
			}
			// A stop before the moment of the revoke: the owner revokes after the restart.
			if revokeBefore == 4 || (stopAt != never && revokeBefore > stopAt) {
				revokeErr = m.revoke(id)
			}
			again, err := m.svc.Join(ctx, token, bob)
			require.NoError(t, err)
			if revokeErr == nil {
				require.Equal(t, tenants.InviteUnknown, again.State, "stop at %d, revoke at %d", stopAt, revokeBefore)
				require.False(t, m.has(bob), "stop at %d, revoke at %d", stopAt, revokeBefore)
				continue
			}
			require.Equal(t, 404, errx.HTTPStatus(revokeErr))
			require.True(t, m.has(bob), "stop at %d, revoke at %d", stopAt, revokeBefore)
			late, err := m.svc.Join(ctx, token, bson.NewObjectID().Hex())
			require.NoError(t, err)
			require.Equal(t, tenants.InviteUsed, late.State)
		}
	}
	list, err := m.svc.Shared(ctx, m.owner)
	require.NoError(t, err)
	require.Empty(t, list[0].Invites, "every link is used up or revoked")
}

// A link that was taken by a join that did not finish stays on the owner's
// page, and signed out the person is still offered the sign-in.
func TestShared_ShowsATakenLink(t *testing.T) {
	ctx := context.Background()
	m := newTeam(t)
	token, _ := m.invite()
	hub, err := service.New(&dying{Mongo: m.st, stopAt: 2})
	require.NoError(t, err)
	_, err = hub.Join(ctx, token, bson.NewObjectID().Hex())
	require.ErrorIs(t, err, errStopped)
	list, err := m.svc.Shared(ctx, m.owner)
	require.NoError(t, err)
	require.Len(t, list[0].Invites, 1)
	require.NotNil(t, list[0].Invites[0].UsedBy)
	v, err := m.svc.LookInvite(ctx, token, "")
	require.NoError(t, err)
	require.Equal(t, tenants.InviteOpen, v.State)

	// Stopped one write later the person is in, and the link is no news to the owner.
	bob := bson.NewObjectID().Hex()
	token, _ = m.invite()
	hub, err = service.New(&dying{Mongo: m.st, stopAt: 3})
	require.NoError(t, err)
	_, err = hub.Join(ctx, token, bob)
	require.ErrorIs(t, err, errStopped)
	require.True(t, m.has(bob))
	list, err = m.svc.Shared(ctx, m.owner)
	require.NoError(t, err)
	require.Len(t, list[0].Invites, 1, "only the first link")
	require.Len(t, list[0].Members, 2)
	v, err = m.svc.Join(ctx, token, bob)
	require.NoError(t, err)
	require.Equal(t, tenants.InviteOpen, v.State, "pressing Join again opens the tenant")
	v, err = m.svc.Join(ctx, token, bob)
	require.NoError(t, err)
	require.Equal(t, tenants.InviteMember, v.State, "once")
}

// A person presses Join twice on one link and once on another while the owner
// revokes the first: the other link lets them in whatever happens to the first,
// and alone the first lets them in exactly when the revoke was refused.
func TestJoin_AtOnceWithARevoke(t *testing.T) {
	ctx := context.Background()
	m := newTeam(t)
	for round := range 200 {
		bob := bson.NewObjectID().Hex()
		first, firstID := m.invite()
		tokens := []string{first, first}
		withOther := round%2 == 0
		var otherID string
		if withOther {
			var other string
			other, otherID = m.invite()
			tokens = append(tokens, other)
		}
		errs := make([]error, len(tokens))
		var revokeErr error
		var wg sync.WaitGroup
		for i := range tokens {
			wg.Go(func() { _, errs[i] = m.svc.Join(ctx, tokens[i], bob) })
		}
		wg.Go(func() { revokeErr = m.revoke(firstID) })
		wg.Wait()
		for _, err := range errs {
			require.NoError(t, err)
		}
		require.Equal(t, withOther || revokeErr != nil, m.has(bob))
		if withOther {
			_ = m.revoke(otherID) // left free when the first link was quicker; the number of open ones is limited
		}
	}
}

// Of a take and a revoke at the same moment exactly one succeeds.
func TestTakeInvite_OrRevoke(t *testing.T) {
	m := newTeam(t)
	for range 200 {
		_, id := m.invite()
		oid, err := bson.ObjectIDFromHex(id)
		require.NoError(t, err)
		var takeErr, revokeErr error
		var wg sync.WaitGroup
		wg.Go(func() { takeErr = m.st.TakeInvite(context.Background(), oid, bson.NewObjectID(), utc.Now()) })
		wg.Go(func() { revokeErr = m.revoke(id) })
		wg.Wait()
		require.NotEqual(t, takeErr == nil, revokeErr == nil)
		if takeErr == nil {
			require.NoError(t, m.st.CloseInvite(context.Background(), oid, utc.Now()))
		}
	}
}
