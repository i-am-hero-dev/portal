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

func TestTaskRef_ExtractsKeyOrID(t *testing.T) {
	tests := []struct{ in, want string }{
		{"HERO-12", "HERO-12"},
		{"  HERO-12 ", "HERO-12"},
		{"6b102593f300000000009718", "6b102593f300000000009718"},
		{"https://iamhero.dev/tasks/6b102593f300000000009718", "6b102593f300000000009718"},
		{"https://iamhero.dev/tasks/6b102593f300000000009718/runs?x=1#y", "6b102593f300000000009718"},
		{"https://iamhero.dev/t/HERO-310", "HERO-310"},
		{"/tasks/6b102593f300000000009718", "6b102593f300000000009718"},
		{"https://iamhero.dev/projects/HERO", "https://iamhero.dev/projects/HERO"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, task.CleanRef(tt.in), tt.in)
	}
}

// S1 + S2: a web URL and a bare id both resolve by id; a key resolves by key.
func TestTaskService_GetByKey_AcceptsURLAndID(t *testing.T) {
	id := bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(_ context.Context, got bson.ObjectID) (*taskmodel.Task, error) {
			if got != id {
				return nil, task.ErrTaskNotFound
			}
			return &taskmodel.Task{ID: id, Key: "HERO-12"}, nil
		},
		findByKeyFn: func(_ context.Context, key string) (*taskmodel.Task, error) {
			if key != "HERO-12" {
				return nil, task.ErrTaskNotFound
			}
			return &taskmodel.Task{ID: id, Key: "HERO-12"}, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})

	for _, in := range []string{"HERO-12", id.Hex(), "https://iamhero.dev/tasks/" + id.Hex(), "https://iamhero.dev/t/HERO-12"} {
		got, err := svc.GetByKey(testCtx(), in)
		require.NoError(t, err, in)
		assert.Equal(t, "HERO-12", got.Key, in)
	}
}

// S3: storage scopes FindByID by tenant; an id it does not find stays not found.
func TestTaskService_GetByKey_ForeignIDNotFound(t *testing.T) {
	store := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})

	_, err := svc.GetByKey(testCtx(), "https://iamhero.dev/tasks/"+bson.NewObjectID().Hex())
	require.ErrorIs(t, err, task.ErrTaskNotFound)
}
