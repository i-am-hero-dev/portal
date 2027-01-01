package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestSnoozeTask_ClearsFlag_AndAddsStatusHistoryEntry(t *testing.T) {
	taskOID := bson.NewObjectID()
	cleared := false
	var updatedTask *taskmodel.Task

	taskStorage := &mockStaleTaskStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			now := utc.Now()
			staleAt := utc.Now()
			return &taskmodel.Task{
				ID: taskOID, Key: "TEST-5", Status: taskmodel.StatusInProgress,
				StaleAt: &staleAt, LastStatusChangeAt: &now,
			}, nil
		},
		clearStaleFn: func(_ context.Context, _ bson.ObjectID) error {
			cleared = true
			return nil
		},
		updateFn: func(_ context.Context, t *taskmodel.Task) error {
			updatedTask = t
			return nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	err := svc.SnoozeTask(context.Background(), taskOID.Hex())
	require.NoError(t, err)
	assert.True(t, cleared)
	require.NotNil(t, updatedTask)
	// Should have a synthetic StatusHistory entry.
	require.NotEmpty(t, updatedTask.StatusHistory)
	last := updatedTask.StatusHistory[len(updatedTask.StatusHistory)-1]
	assert.Equal(t, "snoozed", last.Reason)
	assert.Equal(t, "system", last.ChangedBy)
}

func TestGetStaleCount_ReturnsCount(t *testing.T) {
	projectOID := bson.NewObjectID()
	taskStorage := &mockStaleTaskStorage{
		findStaleByProjectFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{{}, {}, {}}, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	count, err := svc.GetStaleCount(context.Background(), projectOID.Hex())
	require.NoError(t, err)
	assert.Equal(t, 3, count)
}

func TestListStaleTasks_ReturnsTasks(t *testing.T) {
	projectOID := bson.NewObjectID()
	now := utc.Now()
	staleAt := now.Add(-2 * 24 * time.Hour)

	taskStorage := &mockStaleTaskStorage{
		findStaleByProjectFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{
				{ID: bson.NewObjectID(), Key: "T-1", Title: "Task 1", Status: taskmodel.StatusInProgress, StaleAt: &staleAt, DaysSinceLastChange: 10},
				{ID: bson.NewObjectID(), Key: "T-2", Title: "Task 2", Status: taskmodel.StatusTodo, StaleAt: &staleAt, DaysSinceLastChange: 20},
			}, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	tasks, err := svc.ListStaleTasks(context.Background(), projectOID.Hex())
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	assert.Equal(t, "T-1", tasks[0].TaskKey)
	assert.Equal(t, 10, tasks[0].DaysSinceLastChange)
	assert.Equal(t, "T-2", tasks[1].TaskKey)
	assert.Equal(t, 20, tasks[1].DaysSinceLastChange)
}

func TestListStaleTasks_EmptyProject(t *testing.T) {
	projectOID := bson.NewObjectID()
	taskStorage := &mockStaleTaskStorage{
		findStaleByProjectFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return nil, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	tasks, err := svc.ListStaleTasks(context.Background(), projectOID.Hex())
	require.NoError(t, err)
	assert.Empty(t, tasks)
}
