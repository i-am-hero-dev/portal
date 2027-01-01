package web

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

type dependencyReader struct {
	calls int
	ids   []bson.ObjectID
}

func (r *dependencyReader) ByIDs(_ context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error) {
	r.calls++
	r.ids = ids
	return []*taskmodel.Task{
		{ID: ids[0], Key: "DEMO-1", Title: "First", Status: taskmodel.StatusDone},
		{ID: ids[2], Key: "DEMO-3", Title: "Third"},
	}, nil
}

func TestReadDependencies_UsesOneBatchAndKeepsVisibleOrder(t *testing.T) {
	ids := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()}
	r := &dependencyReader{}
	h := &Handler{dependencyTasks: r}
	got := h.readDependencies(context.Background(), ids)
	require.Equal(t, 1, r.calls)
	require.Equal(t, ids, r.ids)
	require.Equal(t, []DepView{
		{ID: ids[0].Hex(), Key: "DEMO-1", Title: "First", Done: true},
		{ID: ids[2].Hex(), Key: "DEMO-3", Title: "Third"},
	}, got)
	require.Empty(t, h.readDependencies(context.Background(), nil))
	require.Equal(t, 1, r.calls)
}
