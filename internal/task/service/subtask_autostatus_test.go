package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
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
	var stopped bson.ObjectID
	svc.SetHostedStop(func(_ context.Context, id bson.ObjectID) error { stopped = id; return nil })
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parentID))
	require.Equal(t, parentID, stopped)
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

// A parked or cancelled parent is not closed by its last subtask: nobody decided
// to do it, and parking a task must not be a way around its review.
func TestTaskService_AutoComplete_LeavesParkedAndCancelledParents(t *testing.T) {
	for _, status := range []string{taskmodel.StatusSomeday, taskmodel.StatusCancelled} {
		parentID := bson.NewObjectID()
		parent := &taskmodel.Task{ID: parentID, Status: status}
		svc, _ := newTestService(t, &mockStorage{ // no updateFn: a write panics
			findByIDFn:            func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return parent, nil },
			countByParentStatusFn: func(context.Context, bson.ObjectID, string) (int64, error) { return 0, nil },
		}, &mockProjectStorage{})
		require.NoError(t, svc.checkParentAutoComplete(testCtx(), parentID))
		assert.Equal(t, status, parent.Status)
	}
}

// The project's workflow cannot open the way from a built-in status to done.
func TestTaskService_NormalUpdate_WorkflowEdgeFromSomedayToDoneIsRefused(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusSomeday}
	svc, _ := newTestService(t, &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return tk, nil },
	}, &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{Settings: projectmodel.Settings{StatusWorkflow: &taskmodel.StatusWorkflow{
			Statuses:    []string{taskmodel.StatusTodo, taskmodel.StatusSomeday, taskmodel.StatusDone},
			Transitions: map[string][]string{taskmodel.StatusSomeday: {taskmodel.StatusDone}},
		}}}, nil
	}})
	done := taskmodel.StatusDone
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.ErrorIs(t, err, task.ErrInvalidTransition)
}
