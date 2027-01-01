package dispatch

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

func TestDispatchInputRoundTripPreservesActorAndScope(t *testing.T) {
	in := Input{
		ID: bson.NewObjectID(), TenantID: "tenant-a", Person: "alice", Instruction: "check the tests",
		Actor: actor.Actor{ID: "alice", Type: actor.TypeUser, Name: "Alice"},
		Scope: &areascope.Scope{Areas: []string{"work"}, ProjectIDs: []bson.ObjectID{bson.NewObjectID()}},
		Focus: "work",
	}
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	var decoded Input
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, in, decoded)
	ctx := decoded.context(context.Background())
	require.Equal(t, in.TenantID, tenant.Get(ctx))
	require.Equal(t, in.Actor, actor.FromContext(ctx, ""))
	require.Equal(t, in.Scope, areascope.From(ctx))
	require.Equal(t, "alice", actor.Owner(ctx))
	require.Equal(t, in.Focus, areascope.Focus(ctx))
}
