package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
)

// members is a registry that lists fixed members per tenant.
type members struct {
	tenants.Storage
	byTenant map[bson.ObjectID][]model.Member
}

func (m *members) MembersOf(_ context.Context, id bson.ObjectID) ([]model.Member, error) {
	return m.byTenant[id], nil
}

// A shared tenant lists its members; a personal tenant whose membership
// record is missing still lists its owner, whose id is the tenant's id.
func TestMemberIDs(t *testing.T) {
	shared, a, b, lone := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	st := &members{byTenant: map[bson.ObjectID][]model.Member{
		shared: {{TenantID: shared, UserID: a}, {TenantID: shared, UserID: b}},
	}}
	svc, err := service.New(st)
	require.NoError(t, err)

	got, err := svc.MemberIDs(context.Background(), shared.Hex())
	require.NoError(t, err)
	assert.Equal(t, []string{a.Hex(), b.Hex()}, got)

	got, err = svc.MemberIDs(context.Background(), lone.Hex())
	require.NoError(t, err)
	assert.Equal(t, []string{lone.Hex()}, got)

	_, err = svc.MemberIDs(context.Background(), "nope")
	assert.Equal(t, 422, errx.HTTPStatus(err))
}
