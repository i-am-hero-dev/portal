package mg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestMustWithOwner(t *testing.T) {
	legacy := bson.E{Key: "ownerID", Value: bson.D{{Key: "$in", Value: bson.A{"alice", nil, ""}}}}
	own := tenant.Set(context.Background(), "alice")
	team := tenant.Set(context.Background(), "team")

	require.Equal(t, bson.D{{Key: "tenantID", Value: "alice"}, {Key: "x", Value: 1}, legacy}, MustWithOwner(own, bson.D{{Key: "x", Value: 1}}), "no person named: the tenant's")
	require.Contains(t, MustWithOwner(actor.WithOwner(own, "alice"), bson.D{}), legacy)
	require.Contains(t, MustWithOwner(actor.WithOwner(team, "bob"), bson.D{}), bson.E{Key: "ownerID", Value: "bob"}, "a record without an owner is not a member's")
	require.Panics(t, func() { MustWithOwner(context.Background(), bson.D{}) })
}
