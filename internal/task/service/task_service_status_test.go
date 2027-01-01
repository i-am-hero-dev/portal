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

// projectWithWorkflow returns a project with the default workflow.
func projectWithWorkflow(id bson.ObjectID) *projectmodel.Project {
	return &projectmodel.Project{
		ID:  id,
		Key: "HERO",
		Settings: projectmodel.Settings{
			StatusWorkflow: taskmodel.DefaultWorkflow(),
		},
	}
}

func TestTaskService_Update_ValidStatusTransition(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:        taskOID,
		ProjectID: projectOID,
		Title:     "Test",
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}

	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(projectOID), nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, projStore)

	newStatus := "in_progress"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &newStatus})
	require.NoError(t, err)
	assert.Equal(t, "in_progress", result.Status)
}

func TestTaskService_Update_InvalidStatusTransition(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:        taskOID,
		ProjectID: projectOID,
		Title:     "Test",
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}

	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(projectOID), nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
	}
	svc, _ := newTestService(t, taskStore, projStore)

	// todo -> done is not allowed in default workflow.
	badStatus := "done"
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &badStatus})
	assert.ErrorIs(t, err, task.ErrInvalidTransition)
}

func TestTaskService_Update_StatusNotInWorkflow(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:        taskOID,
		ProjectID: projectOID,
		Title:     "Test",
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}

	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(projectOID), nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
	}
	svc, _ := newTestService(t, taskStore, projStore)

	// "archived" is not in the default workflow.
	unknown := "archived"
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &unknown})
	assert.ErrorIs(t, err, task.ErrInvalidStatus)
}

func TestTaskService_Update_NilWorkflowUsesDefault(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:        taskOID,
		ProjectID: projectOID,
		Title:     "Test",
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}

	// Project with nil workflow (legacy project).
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, projStore)

	// Should use default workflow: todo -> in_progress is valid.
	newStatus := "in_progress"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &newStatus})
	require.NoError(t, err)
	assert.Equal(t, "in_progress", result.Status)
}

func TestTaskService_Update_StatusTrimAndLowercase(t *testing.T) {
	taskOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:        taskOID,
		ProjectID: projectOID,
		Title:     "Test",
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}

	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(projectOID), nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, projStore)

	// Status with whitespace and uppercase should be normalized.
	messy := "  In_Progress  "
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Status: &messy})
	require.NoError(t, err)
	assert.Equal(t, "in_progress", result.Status)
}
