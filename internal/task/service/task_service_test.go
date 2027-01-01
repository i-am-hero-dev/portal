package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestTaskService_Create_GeneratesUniqueKey(t *testing.T) {
	projectOID := bson.NewObjectID()
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}

	var created *taskmodel.Task
	taskStore := &mockStorage{
		nextNumberFn: func(_ context.Context, _ bson.ObjectID) (int64, error) {
			return 42, nil
		},
		createFn: func(_ context.Context, t *taskmodel.Task) error {
			t.ID = bson.NewObjectID()
			created = t
			return nil
		},
	}

	svc, pub := newTestService(t, taskStore, projStore)
	result, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: projectOID.Hex(),
		Title:     "My first task",
	})

	require.NoError(t, err)
	assert.Equal(t, "HERO-42", result.Key)
	assert.Equal(t, int64(42), result.Number)
	assert.Equal(t, taskmodel.StatusTodo, result.Status)
	assert.Equal(t, "My first task", result.Title)
	assert.Equal(t, "tenant-1", created.TenantID)

	// Verify task.created event was published.
	require.Len(t, pub.published, 1)
	assert.Equal(t, "task.created", pub.published[0].EventType)
}

func TestTaskService_Create_ValidatesEmptyTitle(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Title:     "   ",
	})
	assert.ErrorIs(t, err, task.ErrTaskTitleRequired)
}

func TestTaskService_Create_ValidatesTitleTooLong(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	longTitle := make([]byte, 201)
	for i := range longTitle {
		longTitle[i] = 'a'
	}
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Title:     string(longTitle),
	})
	assert.ErrorIs(t, err, task.ErrTaskTitleTooLong)
}

func TestTaskService_Create_InvalidProjectID(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: "not-a-valid-oid",
		Title:     "Valid title",
	})
	assert.ErrorIs(t, err, project.ErrProjectNotFound)
}

func TestTaskService_Update_AppliesChanges(t *testing.T) {
	taskOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID:    taskOID,
		Title: "Old title",
	}

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error {
			return nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	newTitle := "New title"
	result, err := svc.Update(testCtx(), taskOID.Hex(), &task.UpdateInput{
		Title: &newTitle,
	})

	require.NoError(t, err)
	assert.Equal(t, "New title", result.Title)
}

func TestTaskService_Delete_SoftDeletes(t *testing.T) {
	taskOID := bson.NewObjectID()
	deleted := false
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: taskOID, ParentTaskID: nil}, nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			if id == taskOID {
				deleted = true
			}
			return nil
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return nil, nil // No subtasks
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.Delete(testCtx(), taskOID.Hex())

	require.NoError(t, err)
	assert.True(t, deleted)
}

func TestTaskService_List_ByProjectID(t *testing.T) {
	projectOID := bson.NewObjectID()
	expected := []*taskmodel.Task{
		{ID: bson.NewObjectID(), Key: "HERO-1"},
		{ID: bson.NewObjectID(), Key: "HERO-2"},
	}
	taskStore := &mockStorage{
		findByProjectFn: func(_ context.Context, pid bson.ObjectID) ([]*taskmodel.Task, error) {
			assert.Equal(t, projectOID, pid)
			return expected, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	result, err := svc.List(testCtx(), projectOID.Hex())

	require.NoError(t, err)
	assert.Len(t, result, 2)
}

func TestService_GetByID_Success(t *testing.T) {
	taskOID := bson.NewObjectID()
	expected := &taskmodel.Task{ID: taskOID, Key: "HERO-1", Title: "Found task"}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			assert.Equal(t, taskOID, id)
			return expected, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	result, err := svc.GetByID(testCtx(), taskOID.Hex())

	require.NoError(t, err)
	assert.Equal(t, expected, result)
}

func TestService_GetByID_NotFound(t *testing.T) {
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.GetByID(testCtx(), bson.NewObjectID().Hex())

	assert.ErrorIs(t, err, task.ErrTaskNotFound)
}

func TestService_GetByID_InvalidID(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	_, err := svc.GetByID(testCtx(), "invalid-hex")

	assert.ErrorIs(t, err, task.ErrTaskNotFound)
}

func TestService_GetByKey_Success(t *testing.T) {
	expected := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-7", Title: "Keyed task"}
	taskStore := &mockStorage{
		findByKeyFn: func(_ context.Context, key string) (*taskmodel.Task, error) {
			assert.Equal(t, "HERO-7", key)
			return expected, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	result, err := svc.GetByKey(testCtx(), "HERO-7")

	require.NoError(t, err)
	assert.Equal(t, expected, result)
}

func TestService_GetByKey_NotFound(t *testing.T) {
	taskStore := &mockStorage{
		findByKeyFn: func(_ context.Context, _ string) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.GetByKey(testCtx(), "NOPE-999")

	assert.ErrorIs(t, err, task.ErrTaskNotFound)
}

func TestTaskService_Create_RejectsDeletedProject(t *testing.T) {
	deletedAt := utc.Now()
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{
				ID:        bson.NewObjectID(),
				Key:       "DEAD",
				DeletedAt: &deletedAt,
			}, nil
		},
	}

	svc, _ := newTestService(t, &mockStorage{}, projStore)
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Title:     "Should fail",
	})
	assert.ErrorIs(t, err, project.ErrProjectNotFound)
}
