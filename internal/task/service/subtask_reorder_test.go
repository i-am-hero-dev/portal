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

func TestTaskService_ReorderSubtask_Valid(t *testing.T) {
	parentOID := bson.NewObjectID()
	sub1 := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parentOID, DependencyOrder: 0}
	sub2 := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parentOID, DependencyOrder: 1}
	sub3 := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parentOID, DependencyOrder: 2}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == sub1.ID {
				return sub1, nil
			}
			return nil, task.ErrTaskNotFound
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{sub1, sub2, sub3}, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.ReorderSubtask(testCtx(), sub1.ID.Hex(), 2)
	require.NoError(t, err)
	assert.Equal(t, 2, sub1.DependencyOrder)
}

func TestTaskService_ReorderSubtask_OutOfBounds(t *testing.T) {
	parentOID := bson.NewObjectID()
	sub1 := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parentOID, DependencyOrder: 0}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return sub1, nil
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{sub1}, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.ReorderSubtask(testCtx(), sub1.ID.Hex(), 5)
	assert.Error(t, err)
}

func TestTaskService_ReorderSubtask_NotSubtask(t *testing.T) {
	rootTask := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: nil}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return rootTask, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.ReorderSubtask(testCtx(), rootTask.ID.Hex(), 0)
	assert.Error(t, err)
}

func TestTaskService_ReorderSubtask_SamePosition(t *testing.T) {
	parentOID := bson.NewObjectID()
	sub1 := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parentOID, DependencyOrder: 1}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return sub1, nil
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{{}, sub1, {}}, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.ReorderSubtask(testCtx(), sub1.ID.Hex(), 1)
	require.NoError(t, err)
}
