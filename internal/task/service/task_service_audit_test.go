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
)

func TestTaskService_Update_StatusChange_RecordsHistory(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID: taskOID, Status: taskmodel.StatusTodo, ProjectID: projectOID,
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}

	svc, _, _ := newTestServiceWithAudit(t, taskStore, projStore)
	newStatus := taskmodel.StatusInProgress
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &newStatus, ConflictBack: true})

	require.NoError(t, err)
	require.Len(t, result.StatusHistory, 1)
	assert.Equal(t, taskmodel.StatusTodo, result.StatusHistory[0].From)
	assert.Equal(t, taskmodel.StatusInProgress, result.StatusHistory[0].To)
	assert.Equal(t, "tenant-1", result.StatusHistory[0].ChangedBy)
	assert.NotZero(t, result.StatusHistory[0].ChangedAt)
	assert.True(t, result.StatusHistory[0].ConflictBack)
}

func TestTaskService_Update_NoStatusChange_NoHistory(t *testing.T) {
	taskOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID: taskOID, Status: taskmodel.StatusTodo, Title: "Old title",
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}

	svc, _, auditMock := newTestServiceWithAudit(t, taskStore, &mockProjectStorage{})
	newTitle := "New title"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Title: &newTitle})

	require.NoError(t, err)
	assert.Empty(t, result.StatusHistory)
	assert.Empty(t, auditMock.entries)
}

func TestTaskService_Update_StatusChange_CallsAuditService(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID: taskOID, Status: taskmodel.StatusTodo, ProjectID: projectOID,
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}

	svc, _, auditMock := newTestServiceWithAudit(t, taskStore, projStore)
	newStatus := taskmodel.StatusInProgress
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &newStatus})

	require.NoError(t, err)
	require.Len(t, auditMock.entries, 1)
	assert.Equal(t, "task", auditMock.entries[0].ObjectResource)
	assert.Equal(t, "tenant-1", auditMock.entries[0].UserID)
	assert.Equal(t, taskOID.Hex(), auditMock.entries[0].ObjectID)
}

func TestTaskService_AutoComplete_RecordsHistory(t *testing.T) {
	parentOID := bson.NewObjectID()
	subtaskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()

	parentTask := &taskmodel.Task{ID: parentOID, Status: taskmodel.StatusInProgress, ProjectID: projectOID}
	subtaskTask := &taskmodel.Task{
		ID: subtaskOID, ParentTaskID: &parentOID, Status: taskmodel.StatusReview,
		ProjectID: projectOID,
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == subtaskOID {
				return subtaskTask, nil
			}
			if id == parentOID {
				return parentTask, nil
			}
			return nil, task.ErrTaskNotFound
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
		countByParentStatusFn: func(_ context.Context, _ bson.ObjectID, _ string) (int64, error) {
			return 0, nil // All subtasks done
		},
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{
				ID: projectOID, Key: "HERO",
				Settings: projectmodel.Settings{
					StatusWorkflow: &taskmodel.StatusWorkflow{
						Statuses:    []string{"todo", "in_progress", "review", "done"},
						Transitions: map[string][]string{"review": {"in_progress", "done"}},
					},
				},
			}, nil
		},
	}

	svc, _, _ := newTestServiceWithAudit(t, taskStore, projStore)
	doneStatus := taskmodel.StatusDone
	_, err := svc.Update(testCtx(), subtaskOID.Hex(), &task.UpdateInput{Status: &doneStatus})

	require.NoError(t, err)
	require.Len(t, parentTask.StatusHistory, 1)
	assert.Equal(t, "system", parentTask.StatusHistory[0].ChangedBy)
	assert.Equal(t, "auto-complete", parentTask.StatusHistory[0].Reason)
	assert.Equal(t, taskmodel.StatusInProgress, parentTask.StatusHistory[0].From)
	assert.Equal(t, taskmodel.StatusDone, parentTask.StatusHistory[0].To)
}

func TestTaskService_AutoRevert_RecordsHistory(t *testing.T) {
	parentOID := bson.NewObjectID()
	subtaskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()

	parentTask := &taskmodel.Task{ID: parentOID, Status: taskmodel.StatusDone, ProjectID: projectOID}
	subtaskTask := &taskmodel.Task{
		ID: subtaskOID, ParentTaskID: &parentOID, Status: taskmodel.StatusDone,
		ProjectID: projectOID,
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == subtaskOID {
				return subtaskTask, nil
			}
			if id == parentOID {
				return parentTask, nil
			}
			return nil, task.ErrTaskNotFound
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{
				ID: projectOID, Key: "HERO",
				Settings: projectmodel.Settings{
					StatusWorkflow: &taskmodel.StatusWorkflow{
						Statuses:    []string{"todo", "in_progress", "review", "done"},
						Transitions: map[string][]string{"done": {"review"}},
					},
				},
			}, nil
		},
	}

	svc, _, _ := newTestServiceWithAudit(t, taskStore, projStore)
	reviewStatus := taskmodel.StatusReview
	_, err := svc.Update(testCtx(), subtaskOID.Hex(), &task.UpdateInput{Status: &reviewStatus})

	require.NoError(t, err)
	require.Len(t, parentTask.StatusHistory, 1)
	assert.Equal(t, "system", parentTask.StatusHistory[0].ChangedBy)
	assert.Equal(t, "auto-revert", parentTask.StatusHistory[0].Reason)
	assert.Equal(t, taskmodel.StatusDone, parentTask.StatusHistory[0].From)
	assert.Equal(t, taskmodel.StatusInProgress, parentTask.StatusHistory[0].To)
}
