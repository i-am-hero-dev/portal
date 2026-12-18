package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Auto-completion stamps CompletedAt and LastStatusChangeAt like a manual
// status change does.
func TestTaskService_AutoComplete_SetsCompletedAt(t *testing.T) {
	parentID := bson.NewObjectID()
	tasks := map[bson.ObjectID]*taskmodel.Task{parentID: {ID: parentID, Status: taskmodel.StatusInProgress}}
	store := &mockStorage{
		findByIDFn:            func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) { return tasks[id], nil },
		countByParentStatusFn: func(_ context.Context, _ bson.ObjectID, _ string) (int64, error) { return 0, nil },
		updateFn:              func(_ context.Context, t *taskmodel.Task) error { tasks[t.ID] = t; return nil },
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{}, nil
		},
	})
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parentID))
	assert.Equal(t, taskmodel.StatusDone, tasks[parentID].Status)
	assert.NotNil(t, tasks[parentID].CompletedAt)
	assert.NotNil(t, tasks[parentID].LastStatusChangeAt)
}

// Reopening a subtask reverts its auto-completed parent and clears the
// parent's CompletedAt, so it drops out of "completed this week".
func TestTaskService_AutoRevert_ClearsCompletedAt(t *testing.T) {
	parentID := bson.NewObjectID()
	done := utc.Now()
	tasks := map[bson.ObjectID]*taskmodel.Task{
		parentID: {ID: parentID, Status: taskmodel.StatusDone, CompletedAt: &done},
	}
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) { return tasks[id], nil },
		updateFn:   func(_ context.Context, t *taskmodel.Task) error { tasks[t.ID] = t; return nil },
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{}, nil
		},
	})
	require.NoError(t, svc.checkParentAutoRevert(testCtx(), parentID))
	assert.Equal(t, taskmodel.StatusInProgress, tasks[parentID].Status)
	assert.Nil(t, tasks[parentID].CompletedAt)
	assert.NotNil(t, tasks[parentID].LastStatusChangeAt)
}

// A parent whose steps were all cancelled is not auto-completed: no done
// subtask means no finished work (and no repeat is scheduled).
func TestTaskService_AutoComplete_AllCancelledStaysOpen(t *testing.T) {
	parentID := bson.NewObjectID()
	tasks := map[bson.ObjectID]*taskmodel.Task{parentID: {ID: parentID, Status: taskmodel.StatusInProgress}}
	store := &mockStorage{
		findByIDFn:            func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) { return tasks[id], nil },
		countByParentStatusFn: func(_ context.Context, _ bson.ObjectID, _ string) (int64, error) { return 0, nil },
		countSubtasksFn: func(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
			return map[string]taskmodel.SubtaskCount{}, nil // cancelled ones are not counted at all
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parentID))
	assert.Equal(t, taskmodel.StatusInProgress, tasks[parentID].Status)
}
