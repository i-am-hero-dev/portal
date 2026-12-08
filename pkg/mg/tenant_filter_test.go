package mg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/tenant"
)

func TestWithTenant_AddsTenantFilter(t *testing.T) {
	ctx := tenant.Set(context.Background(), "tenant-abc")
	filter := bson.D{{Key: "email", Value: "test@example.com"}}

	result := WithTenant(ctx, filter)

	assert.Len(t, result, 2)
	assert.Equal(t, "tenantID", result[0].Key)
	assert.Equal(t, "tenant-abc", result[0].Value)
	assert.Equal(t, "email", result[1].Key)
}

func TestWithTenant_EmptyTenantPassthrough(t *testing.T) {
	ctx := context.Background()
	filter := bson.D{{Key: "email", Value: "test@example.com"}}

	result := WithTenant(ctx, filter)

	assert.Len(t, result, 1)
	assert.Equal(t, "email", result[0].Key)
}

func TestMustWithTenant_AddsTenantFilter(t *testing.T) {
	ctx := tenant.Set(context.Background(), "tenant-xyz")
	filter := bson.D{{Key: "_id", Value: "123"}}

	result := MustWithTenant(ctx, filter)

	assert.Len(t, result, 2)
	assert.Equal(t, "tenantID", result[0].Key)
	assert.Equal(t, "tenant-xyz", result[0].Value)
}

func TestMustWithTenant_PanicsWithoutTenant(t *testing.T) {
	ctx := context.Background()
	filter := bson.D{{Key: "_id", Value: "123"}}

	assert.Panics(t, func() {
		MustWithTenant(ctx, filter)
	})
}
