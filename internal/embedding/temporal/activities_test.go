package temporal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type countingPutter struct{ puts int }

func (c *countingPutter) Put(context.Context, bson.ObjectID, string, string, []float32) error {
	c.puts++
	return nil
}

// An empty TenantID must not reach storage: mg.WithTenant would drop the filter (HERO-264).
func TestStoreVectors_RejectsEmptyTenant(t *testing.T) {
	p := &countingPutter{}
	in := StoreInput{Model: "m", Items: items(1), Vectors: [][]float32{{1}}}

	require.Error(t, storeVectors(p)(context.Background(), in))
	assert.Zero(t, p.puts)

	in.TenantID = "u1"
	require.NoError(t, storeVectors(p)(context.Background(), in))
	assert.Equal(t, 1, p.puts)
}
