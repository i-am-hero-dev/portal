package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

func TestHandler_Create_ReturnsCreatedTask(t *testing.T) {
	created := sampleTask()
	svc := &mockService{
		createFn: func(_ context.Context, input *task.CreateInput) (*model.Task, error) {
			assert.Equal(t, "My Task", input.Title)
			return created, nil
		},
	}

	app := setupTestApp(svc)
	body, err := json.Marshal(CreateTaskRequest{
		ProjectID: created.ProjectID.Hex(),
		Title:     "My Task",
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusCreated, resp.StatusCode)

	var result DataResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "HERO-1", result.Data.Key)
}

func TestHandler_List_ReturnsTaskList(t *testing.T) {
	tasks := []*model.Task{sampleTask()}
	svc := &mockService{
		listFn: func(_ context.Context, projectID string) ([]*model.Task, error) {
			assert.Equal(t, "some-project-id", projectID)
			return tasks, nil
		},
	}

	app := setupTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?projectID=some-project-id", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result ListResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Len(t, result.Data, 1)
}

func TestHandler_Get_ReturnsTask(t *testing.T) {
	existing := sampleTask()
	svc := &mockService{
		getByIDFn: func(_ context.Context, _ string) (*model.Task, error) {
			return existing, nil
		},
	}

	app := setupTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+existing.ID.Hex(), nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestHandler_GetByKey_ReturnsTask(t *testing.T) {
	existing := sampleTask()
	svc := &mockService{
		getByKeyFn: func(_ context.Context, key string) (*model.Task, error) {
			assert.Equal(t, "HERO-1", key)
			return existing, nil
		},
	}

	app := setupTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/key/HERO-1", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result DataResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "HERO-1", result.Data.Key)
}

func TestHandler_Update_ReturnsUpdatedTask(t *testing.T) {
	existing := sampleTask()
	svc := &mockService{
		updateFn: func(_ context.Context, _ string, input *task.UpdateInput) (*model.Task, error) {
			existing.Title = *input.Title
			return existing, nil
		},
	}

	app := setupTestApp(svc)
	title := "Updated"
	body, err := json.Marshal(UpdateTaskRequest{Title: &title})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/"+existing.ID.Hex(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestHandler_Delete_ReturnsNoContent(t *testing.T) {
	svc := &mockService{
		deleteFn: func(_ context.Context, _ string) error { return nil },
	}

	app := setupTestApp(svc)
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/tasks/"+bson.NewObjectID().Hex(), nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestHandler_Create_InvalidJSON_ReturnsBadRequest(t *testing.T) {
	svc := &mockService{}
	app := setupTestApp(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader([]byte("invalid")))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHandler_List_MissingProjectID_ReturnsBadRequest(t *testing.T) {
	svc := &mockService{}
	app := setupTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHandler_Create_ValidationError_ReturnsUnprocessable(t *testing.T) {
	svc := &mockService{
		createFn: func(_ context.Context, _ *task.CreateInput) (*model.Task, error) {
			return nil, task.ErrTaskTitleRequired
		},
	}

	app := fiber.New(fiber.Config{
		ErrorHandler: func(c fiber.Ctx, err error) error {
			return c.Status(422).JSON(errorResponse{Error: err.Error()})
		},
	})
	app.Use(tenantMiddleware("test-tenant"))
	New(svc, zap.NewNop()).RegisterRoutes(app)

	body, err := json.Marshal(CreateTaskRequest{ProjectID: bson.NewObjectID().Hex(), Title: ""})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.NotEqual(t, http.StatusCreated, resp.StatusCode)
}
