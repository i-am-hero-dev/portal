package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// The cards of one page answer share the task that was loaded for them; any
// other task is read from storage.
func TestGetByID_UsesTheTaskTheRequestLoaded(t *testing.T) {
	loaded := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	other := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
	var read []bson.ObjectID
	st := &mockStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		read = append(read, id)
		return other, nil
	}}
	svc, _ := newTestService(t, st, &mockProjectStorage{})
	ctx := task.WithLoaded(context.Background(), loaded)

	got, err := svc.GetByID(ctx, loaded.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "DEMO-1", got.Key)
	assert.Empty(t, read)

	got, err = svc.GetByID(ctx, other.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "DEMO-2", got.Key)
	assert.Equal(t, []bson.ObjectID{other.ID}, read)
}
