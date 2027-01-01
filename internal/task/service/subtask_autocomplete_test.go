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

func TestTaskService_Update_SubtaskDone_AutoCompletesParent(t *testing.T) {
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
						Statuses: []string{"todo", "in_progress", "review", "done"},
						Transitions: map[string][]string{
							"review": {"in_progress", "done"},
						},
					},
				},
			}, nil
		},
	}

	svc, _, auditMock := newTestServiceWithAudit(t, taskStore, projStore)
	doneStatus := taskmodel.StatusDone
	_, err := svc.Update(testCtx(), subtaskOID.Hex(), &task.UpdateInput{Status: &doneStatus})

	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, parentTask.Status)
	// 2 audit entries: user-initiated subtask change + system auto-complete of parent.
	require.Len(t, auditMock.entries, 2)
	assert.Equal(t, "tenant-1", auditMock.entries[0].UserID) // user change
	assert.Equal(t, "system", auditMock.entries[1].UserID)   // auto-complete
}

func TestTaskService_Update_SubtaskDone_NotAllDone(t *testing.T) {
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
			return 2, nil // 2 subtasks still not done
		},
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{
				ID: projectOID, Key: "HERO",
				Settings: projectmodel.Settings{
					StatusWorkflow: &taskmodel.StatusWorkflow{
						Statuses: []string{"todo", "in_progress", "review", "done"},
						Transitions: map[string][]string{
							"review": {"in_progress", "done"},
						},
					},
				},
			}, nil
		},
	}

	svc, _, auditMock := newTestServiceWithAudit(t, taskStore, projStore)
	doneStatus := taskmodel.StatusDone
	_, err := svc.Update(testCtx(), subtaskOID.Hex(), &task.UpdateInput{Status: &doneStatus})

	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, parentTask.Status) // Unchanged
	// 1 audit entry from the subtask's own status change (user-initiated),
	// but no system auto-complete entry since not all subtasks are done.
	require.Len(t, auditMock.entries, 1)
	assert.Equal(t, "tenant-1", auditMock.entries[0].UserID)
}

func TestTaskService_Update_SubtaskReopened_RevertsParent(t *testing.T) {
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
						Statuses: []string{"todo", "in_progress", "review", "done"},
						Transitions: map[string][]string{
							"done": {"review"},
						},
					},
				},
			}, nil
		},
	}

	svc, _, auditMock := newTestServiceWithAudit(t, taskStore, projStore)
	reviewStatus := taskmodel.StatusReview
	_, err := svc.Update(testCtx(), subtaskOID.Hex(), &task.UpdateInput{Status: &reviewStatus})

	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, parentTask.Status) // Reverted
	// 2 audit entries: user-initiated subtask change + system auto-revert of parent.
	require.Len(t, auditMock.entries, 2)
	assert.Equal(t, "tenant-1", auditMock.entries[0].UserID) // user change
	assert.Equal(t, "system", auditMock.entries[1].UserID)   // auto-revert
}
