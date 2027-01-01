package highlight

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestService_Add_Validates(t *testing.T) {
	s := &Service{} // each input is refused before a collection is used
	ctx := actor.Set(tenant.Set(context.Background(), "t-hl-v"), actor.Actor{ID: "u1", Type: actor.TypeUser})
	task := bson.NewObjectID()
	for name, in := range map[string]Input{
		"bad target": {Target: "comment", Exact: "x"},
		"bad att id": {Target: "attachment:zz", Exact: "x"},
		"blank":      {Target: TargetDescription, Exact: "   "},
		"too long":   {Target: TargetDescription, Exact: strings.Repeat("a", MaxExact+1)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Add(ctx, task, in)
			require.Error(t, err)
		})
	}
}
