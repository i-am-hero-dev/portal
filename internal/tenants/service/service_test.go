package service_test

import (
	"context"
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

// store records the id it was asked to make a tenant for.
type store struct {
	tenants.Storage
	got []bson.ObjectID
}

func (s *store) EnsurePersonal(_ context.Context, id bson.ObjectID, _ time.Time) error {
	s.got = append(s.got, id)
	return nil
}

// The id is parsed once, here: a valid hex id reaches the storage as an
// ObjectID, anything else is a validation error and creates nothing.
func TestEnsurePersonal_ParsesTheUserID(t *testing.T) {
	st := &store{}
	svc, err := service.New(st)
	require.NoError(t, err)
	id := bson.NewObjectID()
	require.NoError(t, svc.EnsurePersonal(context.Background(), id.Hex()))
	assert.Equal(t, []bson.ObjectID{id}, st.got)

	for _, bad := range []string{"", "not-an-id", "demo"} {
		err := svc.EnsurePersonal(context.Background(), bad)
		assert.Equal(t, 422, errx.HTTPStatus(err), bad)
	}
	assert.Len(t, st.got, 1)
}

func TestNew_RequiresStorage(t *testing.T) {
	_, err := service.New(nil)
	require.Error(t, err)
}

func TestRole_Valid(t *testing.T) {
	assert.True(t, model.RoleOwner.Valid())
	assert.True(t, model.RoleMember.Valid())
	assert.False(t, model.Role("admin").Valid())
	assert.False(t, model.Role("").Valid())
}

// reg is an in-memory registry for the switcher questions.
type reg struct {
	tenants.Storage
	members  []model.Member
	tenantsB map[bson.ObjectID]model.Tenant
	ensured  int
}

func (r *reg) EnsurePersonal(_ context.Context, id bson.ObjectID, _ time.Time) error {
	r.ensured++
	r.tenantsB[id] = model.Tenant{ID: id, Name: model.PersonalName, OwnerID: id, Personal: true}
	r.members = append([]model.Member{{TenantID: id, UserID: id, Role: model.RoleOwner}}, r.members...)
	return nil
}

func (r *reg) MembershipsOf(_ context.Context, u bson.ObjectID) ([]model.Member, error) {
	var out []model.Member
	for _, m := range r.members {
		if m.UserID == u {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *reg) MemberRole(_ context.Context, t, u bson.ObjectID) (model.Role, error) {
	for _, m := range r.members {
		if m.TenantID == t && m.UserID == u {
			return m.Role, nil
		}
	}
	return "", errx.NotFound("not a member")
}

func (r *reg) ByIDs(_ context.Context, ids []bson.ObjectID) ([]model.Tenant, error) {
	var out []model.Tenant
	for _, id := range ids {
		if t, ok := r.tenantsB[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// The personal tenant needs no lookup; a shared one is a member only when the
// registry says so; a malformed id is a plain "no".
func TestIsMember(t *testing.T) {
	alice, bob, shared := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	r := &reg{tenantsB: map[bson.ObjectID]model.Tenant{}, members: []model.Member{{TenantID: shared, UserID: alice, Role: model.RoleMember}}}
	svc, err := service.New(r)
	require.NoError(t, err)
	ctx := context.Background()

	for name, tc := range map[string]struct {
		tenant, user string
		want         bool
	}{
		"own personal tenant":  {alice.Hex(), alice.Hex(), true},
		"someone else's":       {bob.Hex(), alice.Hex(), false},
		"shared, a member":     {shared.Hex(), alice.Hex(), true},
		"shared, not a member": {shared.Hex(), bob.Hex(), false},
		"malformed tenant":     {"x", alice.Hex(), false},
		"empty tenant":         {"", alice.Hex(), false},
		"malformed user":       {alice.Hex(), "x", false},
	} {
		got, err := svc.IsMember(ctx, tc.tenant, tc.user)
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, got, name)
	}
}

// The switcher list has the personal tenant first, then the shared ones with
// the user's role; a user whose personal record is missing gets it made.
func TestChoices_PersonalFirst_MadeWhenMissing(t *testing.T) {
	alice, shared := bson.NewObjectID(), bson.NewObjectID()
	r := &reg{
		tenantsB: map[bson.ObjectID]model.Tenant{shared: {ID: shared, Name: "Family", OwnerID: bson.NewObjectID()}},
		members:  []model.Member{{TenantID: shared, UserID: alice, Role: model.RoleMember}},
	}
	svc, err := service.New(r)
	require.NoError(t, err)

	got, err := svc.Choices(context.Background(), alice.Hex())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, 1, r.ensured, "the missing personal tenant was made")
	assert.Equal(t, tenants.Choice{ID: alice.Hex(), Name: "Personal", Personal: true, Role: model.RoleOwner}, got[0])
	assert.Equal(t, tenants.Choice{ID: shared.Hex(), Name: "Family", Role: model.RoleMember}, got[1])

	_, err = svc.Choices(context.Background(), alice.Hex())
	require.NoError(t, err)
	assert.Equal(t, 1, r.ensured, "made once")
	_, err = svc.Choices(context.Background(), "nope")
	assert.Equal(t, 422, errx.HTTPStatus(err))
}
