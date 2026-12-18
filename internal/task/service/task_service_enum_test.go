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

func newProjectAndTaskStores(t *testing.T) (*mockProjectStorage, *mockStorage, bson.ObjectID) {
	t.Helper()
	projectOID := bson.NewObjectID()
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}
	taskStore := &mockStorage{
		nextNumberFn: func(_ context.Context, _ bson.ObjectID) (int64, error) { return 1, nil },
		createFn: func(_ context.Context, t *taskmodel.Task) error {
			t.ID = bson.NewObjectID()
			return nil
		},
	}
	return projStore, taskStore, projectOID
}

func TestTaskService_Create_DefaultTypeAndPriority(t *testing.T) {
	projStore, taskStore, projectOID := newProjectAndTaskStores(t)
	svc, _ := newTestService(t, taskStore, projStore)

	result, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: projectOID.Hex(),
		Title:     "A task without type or priority",
	})
	require.NoError(t, err)
	assert.Equal(t, "chore", result.Type)
	assert.Equal(t, "medium", result.Priority)
	assert.Nil(t, result.AssigneeID)
}

func TestTaskService_Create_WithTypeAndPriority(t *testing.T) {
	projStore, taskStore, projectOID := newProjectAndTaskStores(t)
	svc, _ := newTestService(t, taskStore, projStore)

	result, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID:  projectOID.Hex(),
		Title:      "Feature task",
		Type:       "feature",
		Priority:   "high",
		AssigneeID: "user-123",
	})
	require.NoError(t, err)
	assert.Equal(t, "feature", result.Type)
	assert.Equal(t, "high", result.Priority)
	require.NotNil(t, result.AssigneeID)
	assert.Equal(t, "user-123", *result.AssigneeID)
}

func TestTaskService_Create_InvalidType(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}, nil
		},
	})
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Title:     "Bad type",
		Type:      "invalid_type",
	})
	assert.ErrorIs(t, err, task.ErrInvalidTaskType)
}

func TestTaskService_Create_InvalidPriority(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}, nil
		},
	})
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Title:     "Bad priority",
		Priority:  "urgent",
	})
	assert.ErrorIs(t, err, task.ErrInvalidPriority)
}

func TestTaskService_Update_Type(t *testing.T) {
	taskOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:       taskOID,
		Title:    "Existing",
		Type:     "chore",
		Priority: "medium",
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})

	newType := "bug"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Type: &newType})
	require.NoError(t, err)
	assert.Equal(t, "bug", result.Type)
	assert.Equal(t, "medium", result.Priority) // unchanged
}

func TestTaskService_Update_Priority(t *testing.T) {
	taskOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:       taskOID,
		Title:    "Existing",
		Type:     "feature",
		Priority: "low",
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})

	newPriority := "critical"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Priority: &newPriority})
	require.NoError(t, err)
	assert.Equal(t, "critical", result.Priority)
	assert.Equal(t, "feature", result.Type) // unchanged
}

func TestTaskService_Update_InvalidType(t *testing.T) {
	taskOID := bson.NewObjectID()
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: taskOID, Title: "Existing"}, nil
		},
	}
	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})

	badType := "nope"
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Type: &badType})
	assert.ErrorIs(t, err, task.ErrInvalidTaskType)
}

func TestTaskService_Update_InvalidPriority(t *testing.T) {
	taskOID := bson.NewObjectID()
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: taskOID, Title: "Existing"}, nil
		},
	}
	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})

	badPriority := "urgent"
	_, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{Priority: &badPriority})
	assert.ErrorIs(t, err, task.ErrInvalidPriority)
}

func TestTaskService_Update_AssigneeID(t *testing.T) {
	taskOID := bson.NewObjectID()
	userID := "user-456"
	existing := &taskmodel.Task{
		ID:         taskOID,
		Title:      "Existing",
		AssigneeID: &userID,
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})

	// Set assignee
	newAssignee := "user-789"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{AssigneeID: &newAssignee})
	require.NoError(t, err)
	require.NotNil(t, result.AssigneeID)
	assert.Equal(t, "user-789", *result.AssigneeID)

	// Unset assignee
	empty := ""
	result, err = svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{AssigneeID: &empty})
	require.NoError(t, err)
	assert.Nil(t, result.AssigneeID)
}
