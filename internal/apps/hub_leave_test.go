package apps

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apps/mocks"
	"iamhero.dev/pkg/utc"
)

// The hub asks the tenant registry on every use of a key: the key of a member who
// was removed stops before any cleanup runs.
func TestWireAPITokens_AsksWhoIsAMember(t *testing.T) {
	ses, db := noDatabase(t, "find api_tokens")
	registry := mocks.NewTenantRegistry(t)
	svc, err := wireAPITokens(t.Context(), ses, registry, zap.NewNop())
	require.NoError(t, err)

	db.ClearResponses()
	db.AddResponses(bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.D{{Key: "id", Value: int64(0)}, {Key: "ns", Value: "test.api_tokens"}, {Key: "firstBatch", Value: bson.A{
		bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "tenantID", Value: "team"}, {Key: "userID", Value: "bob"}, {Key: "lastUsedAt", Value: utc.Now()}},
	}}}}})
	registry.EXPECT().IsMember(mock.Anything, "team", "bob").Return(false, nil)
	_, err = svc.Authenticate(t.Context(), "ihr_removed")
	require.ErrorIs(t, err, apitoken.ErrInvalidToken)
}
