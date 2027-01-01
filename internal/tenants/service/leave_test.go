package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
)

// leaveStore is one shared tenant with its people.
type leaveStore struct {
	tenants.Storage
	tenant model.Tenant
	roles  map[bson.ObjectID]model.Role
	by     map[bson.ObjectID]bson.ObjectID // who left -> who ended it
}

func (s *leaveStore) Get(context.Context, bson.ObjectID) (*model.Tenant, error) {
	return &s.tenant, nil
}

func (s *leaveStore) MemberRole(_ context.Context, tenantID, userID bson.ObjectID) (model.Role, error) {
	if r := s.roles[userID]; r != "" && tenantID == s.tenant.ID {
		return r, nil
	}
	return "", errx.NotFound("not a member")
}

func (s *leaveStore) EndMembership(_ context.Context, _, userID, by bson.ObjectID, _ time.Time) error {
	if s.roles[userID] != model.RoleMember {
		return errx.NotFound("not a member any more")
	}
	delete(s.roles, userID)
	s.by[userID] = by
	return nil
}

func (s *leaveStore) MembersOf(context.Context, bson.ObjectID) ([]model.Member, error) {
	out := make([]model.Member, 0, len(s.roles))
	for id := range s.roles {
		out = append(out, model.Member{UserID: id})
	}
	return out, nil
}

func TestLeaveAndRemove_WhoMay(t *testing.T) {
	alice, bob, carol, dora := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	team := bson.NewObjectID()
	tests := []struct {
		name   string
		do     func(s *service.Service) error
		status int           // 0 = allowed
		left   bson.ObjectID // who is out
		by     bson.ObjectID
	}{
		{"the owner removes a member", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), alice.Hex(), bob.Hex()) }, 0, bob, alice},
		{"a member leaves", func(s *service.Service) error { return s.Leave(t.Context(), team.Hex(), bob.Hex()) }, 0, bob, bob},
		{"the owner cannot leave", func(s *service.Service) error { return s.Leave(t.Context(), team.Hex(), alice.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"the owner cannot remove themself", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), alice.Hex(), alice.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"a member cannot remove another", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), bob.Hex(), carol.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"a member cannot remove the owner", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), bob.Hex(), alice.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"a stranger cannot remove", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), dora.Hex(), bob.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"a stranger cannot leave", func(s *service.Service) error { return s.Leave(t.Context(), team.Hex(), dora.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"nobody leaves their personal tenant", func(s *service.Service) error { return s.Leave(t.Context(), bob.Hex(), bob.Hex()) }, 403, bson.ObjectID{}, bson.ObjectID{}},
		{"not a member any more", func(s *service.Service) error { return s.Remove(t.Context(), team.Hex(), alice.Hex(), dora.Hex()) }, 404, bson.ObjectID{}, bson.ObjectID{}},
		{"malformed ids", func(s *service.Service) error { return s.Leave(t.Context(), "x", "y") }, 403, bson.ObjectID{}, bson.ObjectID{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &leaveStore{
				tenant: model.Tenant{ID: team, OwnerID: alice}, by: map[bson.ObjectID]bson.ObjectID{},
				roles: map[bson.ObjectID]model.Role{alice: model.RoleOwner, bob: model.RoleMember, carol: model.RoleMember},
			}
			svc, err := service.New(st)
			require.NoError(t, err)
			var told, pages []string
			svc.OnLeave(func(_ context.Context, tenantID, userID string) { told = append(told, tenantID+" "+userID) })
			svc.OnPeopleChange(func(userID string) { pages = append(pages, userID) })
			err = tt.do(svc)
			if tt.status != 0 {
				require.Equal(t, tt.status, errx.HTTPStatus(err), "%v", err)
				require.Empty(t, st.by)
				require.Empty(t, told)
				return
			}
			require.NoError(t, err)
			require.Equal(t, map[bson.ObjectID]bson.ObjectID{tt.left: tt.by}, st.by)
			require.Equal(t, []string{team.Hex() + " " + tt.left.Hex()}, told)
			require.ElementsMatch(t, []string{alice.Hex(), bob.Hex(), carol.Hex()}, pages, "also the page of the one who is out")
		})
	}
}
