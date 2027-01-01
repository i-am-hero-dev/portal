package tenant

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSetGet(t *testing.T) {
	ctx := context.Background()
	ctx = Set(ctx, "tenant-123")
	assert.Equal(t, "tenant-123", Get(ctx))
}

func TestGet_Empty(t *testing.T) {
	ctx := context.Background()
	assert.Equal(t, "", Get(ctx))
}

func TestMustGet_Panics(t *testing.T) {
	ctx := context.Background()
	assert.Panics(t, func() {
		MustGet(ctx)
	})
}

func TestMustGet_Success(t *testing.T) {
	ctx := Set(context.Background(), "tenant-456")
	assert.Equal(t, "tenant-456", MustGet(ctx))
}
