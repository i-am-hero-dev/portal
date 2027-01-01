package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestLoaded(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Title: "one"}
	ctx := WithLoaded(context.Background(), tk)

	got, ok := Loaded(ctx, tk.ID.Hex())
	require.True(t, ok)
	got.Title = "changed"
	assert.Equal(t, "one", tk.Title, "a copy of the struct")

	_, ok = Loaded(ctx, bson.NewObjectID().Hex())
	assert.False(t, ok, "another task is read from the database")
	_, ok = Loaded(context.Background(), tk.ID.Hex())
	assert.False(t, ok)
}
