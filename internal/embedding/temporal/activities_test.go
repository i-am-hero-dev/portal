package temporal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/embedding/temporal/mocks"
	"iamhero.dev/pkg/tenant"
)

// An empty TenantID must not reach storage: mg.WithTenant would drop the filter (HERO-264).
func TestStoreVectors_RejectsEmptyTenant(t *testing.T) {
	p := mocks.NewPutter(t) // no expectation yet: a Put would fail the test
	in := StoreInput{Model: "m", Items: items(1), Vectors: [][]float32{{1}}}

	require.Error(t, storeVectors(p)(context.Background(), in))
	p.AssertNotCalled(t, "Put")

	in.TenantID = "u1"
	id, err := bson.ObjectIDFromHex(in.Items[0].TaskID)
	require.NoError(t, err)
	p.EXPECT().Put(mock.Anything, id, "h", "m", []float32{1}).
		Run(func(ctx context.Context, _ bson.ObjectID, _, _ string, _ []float32) {
			assert.Equal(t, "u1", tenant.Get(ctx))
		}).Return(nil).Once()
	require.NoError(t, storeVectors(p)(context.Background(), in))
}
