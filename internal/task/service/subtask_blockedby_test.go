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

func TestTaskService_Update_BlockedBy_ClearEmpty(t *testing.T) {
	parentOID := bson.NewObjectID()
	taskOID := bson.NewObjectID()
	blockerOID := bson.NewObjectID()

	var updatedTask *taskmodel.Task
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{
				ID: taskOID, ParentTaskID: &parentOID, Status: taskmodel.StatusTodo,
				BlockedBy: []bson.ObjectID{blockerOID},
			}, nil
		},
		updateFn: func(_ context.Context, t *taskmodel.Task) error {
			updatedTask = t
			return nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	// Empty slice = clear blockedBy.
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{
		BlockedBy: []string{},
	})
	require.NoError(t, err)
	assert.Nil(t, updatedTask.BlockedBy)
}

func TestTaskService_Update_BlockedBy_SelfReference(t *testing.T) {
	parentOID := bson.NewObjectID()
	taskOID := bson.NewObjectID()

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{
				ID: taskOID, ParentTaskID: &parentOID, Status: taskmodel.StatusTodo,
			}, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{
		BlockedBy: []string{taskOID.Hex()},
	})
	assert.ErrorIs(t, err, task.ErrCircularDependency)
}

func TestTaskService_Update_BlockedBy_NotSibling(t *testing.T) {
	parentA := bson.NewObjectID()
	parentB := bson.NewObjectID()
	taskOID := bson.NewObjectID()
	blockerOID := bson.NewObjectID()

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == taskOID {
				return &taskmodel.Task{ID: taskOID, ParentTaskID: &parentA, Status: taskmodel.StatusTodo}, nil
			}
			if id == blockerOID {
				return &taskmodel.Task{ID: blockerOID, ParentTaskID: &parentB}, nil
			}
			return nil, task.ErrTaskNotFound
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{
		BlockedBy: []string{blockerOID.Hex()},
	})
	assert.Error(t, err)
}

func TestTaskService_Update_BlockedBy_Circular(t *testing.T) {
	parentOID := bson.NewObjectID()
	taskA := bson.NewObjectID()
	taskB := bson.NewObjectID()

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == taskA {
				return &taskmodel.Task{ID: taskA, ParentTaskID: &parentOID, Status: taskmodel.StatusTodo}, nil
			}
			if id == taskB {
				return &taskmodel.Task{
					ID: taskB, ParentTaskID: &parentOID,
					BlockedBy: []bson.ObjectID{taskA}, // B blocks A (cycle)
				}, nil
			}
			return nil, task.ErrTaskNotFound
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.Update(testCtx(), taskA.Hex(), &task.UpdateInput{
		BlockedBy: []string{taskB.Hex()},
	})
	assert.ErrorIs(t, err, task.ErrCircularDependency)
}

func TestTaskService_Update_BlockedBy_TransitiveCycle(t *testing.T) {
	parentOID := bson.NewObjectID()
	taskA := bson.NewObjectID()
	taskB := bson.NewObjectID()
	taskC := bson.NewObjectID()

	// Chain: A wants to block on C, but C blocks B, B blocks A -> transitive cycle.
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			switch id {
			case taskA:
				return &taskmodel.Task{ID: taskA, ParentTaskID: &parentOID, Status: taskmodel.StatusTodo}, nil
			case taskB:
				return &taskmodel.Task{ID: taskB, ParentTaskID: &parentOID, BlockedBy: []bson.ObjectID{taskA}}, nil
			case taskC:
				return &taskmodel.Task{ID: taskC, ParentTaskID: &parentOID, BlockedBy: []bson.ObjectID{taskB}}, nil
			default:
				return nil, task.ErrTaskNotFound
			}
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.Update(testCtx(), taskA.Hex(), &task.UpdateInput{
		BlockedBy: []string{taskC.Hex()},
	})
	assert.ErrorIs(t, err, task.ErrCircularDependency)
}
