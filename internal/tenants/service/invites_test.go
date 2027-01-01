package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
)

// inviteStore knows one tenant and the role of one person in it.
type inviteStore struct {
	tenants.Storage
	tenant  model.Tenant
	role    model.Role
	made    []model.Tenant
	owned   int
	open    int
	invites int
}

func (s *inviteStore) Get(context.Context, bson.ObjectID) (*model.Tenant, error) {
	return &s.tenant, nil
}

func (s *inviteStore) MemberRole(context.Context, bson.ObjectID, bson.ObjectID) (model.Role, error) {
	if s.role == "" {
		return "", errx.NotFound("not a member")
	}
	return s.role, nil
}

func (s *inviteStore) CreateShared(_ context.Context, t *model.Tenant) error {
	s.made = append(s.made, *t)
	return nil
}

func (s *inviteStore) OwnedBy(context.Context, bson.ObjectID) ([]bson.ObjectID, error) {
	return make([]bson.ObjectID, s.owned), nil
}

func (s *inviteStore) OpenInvites(context.Context, []bson.ObjectID, time.Time) ([]model.Invite, error) {
	return make([]model.Invite, s.open), nil
}

func (s *inviteStore) InsertInvite(context.Context, *model.Invite) error { s.invites++; return nil }

func (s *inviteStore) MembersOf(context.Context, bson.ObjectID) ([]model.Member, error) {
	return nil, nil
}

func TestInvite_OnlyTheOwnerOfASharedTenant(t *testing.T) {
	id, me := bson.NewObjectID(), bson.NewObjectID().Hex()
	cases := map[string]struct {
		role     model.Role
		personal bool
		tenant   string
		ok       bool
	}{
		"owner":              {model.RoleOwner, false, id.Hex(), true},
		"member":             {model.RoleMember, false, id.Hex(), false},
		"stranger":           {"", false, id.Hex(), false},
		"personal tenant":    {model.RoleOwner, true, id.Hex(), false},
		"malformed tenantID": {model.RoleOwner, false, "../x", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			st := &inviteStore{tenant: model.Tenant{ID: id, Personal: c.personal}, role: c.role}
			svc, err := service.New(st)
			require.NoError(t, err)
			token, _, err := svc.Invite(context.Background(), c.tenant, me)
			if c.ok {
				require.NoError(t, err)
				assert.Len(t, token, 64)
				assert.Equal(t, 1, st.invites)
				return
			}
			assert.Equal(t, 403, errx.HTTPStatus(err))
			assert.Zero(t, st.invites)
			assert.Equal(t, 403, errx.HTTPStatus(svc.CancelInvite(context.Background(), c.tenant, me, bson.NewObjectID().Hex())))
		})
	}
}

func TestCreateShared_ChecksTheName(t *testing.T) {
	st := &inviteStore{}
	svc, err := service.New(st)
	require.NoError(t, err)
	me := bson.NewObjectID()
	for _, bad := range []string{"", "  ", strings.Repeat("я", 61), "a\x00b", "a\u202eb"} {
		_, badErr := svc.CreateShared(context.Background(), me.Hex(), bad)
		assert.Equal(t, 422, errx.HTTPStatus(badErr), "%q", bad)
	}
	require.Empty(t, st.made)
	_, err = svc.CreateShared(context.Background(), me.Hex(), " "+strings.Repeat("я", 60)+" ")
	require.NoError(t, err)
	require.Len(t, st.made, 1)
	assert.Equal(t, me, st.made[0].OwnerID)
	assert.False(t, st.made[0].Personal)
	assert.NotEqual(t, me, st.made[0].ID)
}

// 20 shared tenants of one person (the personal one comes on top) and 20 open
// links of one tenant are the most there can be.
func TestInvite_Limits(t *testing.T) {
	st := &inviteStore{tenant: model.Tenant{ID: bson.NewObjectID()}, role: model.RoleOwner, owned: 20, open: 19}
	svc, err := service.New(st)
	require.NoError(t, err)
	ctx, me := context.Background(), bson.NewObjectID().Hex()
	_, err = svc.CreateShared(ctx, me, "Team")
	require.NoError(t, err)
	_, _, err = svc.Invite(ctx, st.tenant.TenantID(), me)
	require.NoError(t, err)

	st.owned, st.open = 21, 20
	_, err = svc.CreateShared(ctx, me, "Team")
	require.Equal(t, 422, errx.HTTPStatus(err))
	_, _, err = svc.Invite(ctx, st.tenant.TenantID(), me)
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.Len(t, st.made, 1)
	require.Equal(t, 1, st.invites)
}
