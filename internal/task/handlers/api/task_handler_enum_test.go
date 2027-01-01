package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

func TestHandler_Create_WithNewFields(t *testing.T) {
	created := sampleTask()
	created.Type = "bug"
	created.Priority = "high"
	assignee := "user-1"
	created.AssigneeID = &assignee

	svc := &mockService{
		createFn: func(_ context.Context, input *task.CreateInput) (*model.Task, error) {
			assert.Equal(t, "bug", input.Type)
			assert.Equal(t, "high", input.Priority)
			assert.Equal(t, "user-1", input.AssigneeID)
			return created, nil
		},
	}

	app := setupTestApp(svc)
	body, err := json.Marshal(CreateTaskRequest{
		ProjectID:  created.ProjectID.Hex(),
		Title:      "Bug report",
		Type:       "bug",
		Priority:   "high",
		AssigneeID: "user-1",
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
	assert.Equal(t, "bug", result.Data.Type)
	assert.Equal(t, "high", result.Data.Priority)
	require.NotNil(t, result.Data.AssigneeID)
	assert.Equal(t, "user-1", *result.Data.AssigneeID)
}

func TestHandler_Update_WithNewFields(t *testing.T) {
	existing := sampleTask()
	existing.Type = "chore"

	svc := &mockService{
		updateFn: func(_ context.Context, _ string, input *task.UpdateInput) (*model.Task, error) {
			require.NotNil(t, input.Type)
			assert.Equal(t, "feature", *input.Type)
			existing.Type = *input.Type
			return existing, nil
		},
	}

	app := setupTestApp(svc)
	typ := "feature"
	body, err := json.Marshal(UpdateTaskRequest{Type: &typ})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/"+existing.ID.Hex(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result DataResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "feature", result.Data.Type)
}

func TestHandler_Response_IncludesNewFields(t *testing.T) {
	existing := sampleTask()
	existing.Type = "research"
	existing.Priority = "critical"
	assignee := "user-99"
	existing.AssigneeID = &assignee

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

	var result DataResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "research", result.Data.Type)
	assert.Equal(t, "critical", result.Data.Priority)
	require.NotNil(t, result.Data.AssigneeID)
	assert.Equal(t, "user-99", *result.Data.AssigneeID)
}
