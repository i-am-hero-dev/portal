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
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

func TestHandler_ListSubtasks_ReturnsSubtasks(t *testing.T) {
	parentID := bson.NewObjectID()
	subtasks := []*model.Task{sampleTask(), sampleTask()}
	svc := &mockService{
		listSubtasksFn: func(_ context.Context, id string) ([]*model.Task, error) {
			assert.Equal(t, parentID.Hex(), id)
			return subtasks, nil
		},
	}

	app := setupTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+parentID.Hex()+"/subtasks", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result ListResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Len(t, result.Data, 2)
}

func TestHandler_ListSubtasks_Error(t *testing.T) {
	svc := &mockService{
		listSubtasksFn: func(_ context.Context, _ string) ([]*model.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}

	app := setupTestAppWithErrorHandler(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+bson.NewObjectID().Hex()+"/subtasks", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestHandler_Reorder_ReturnsNoContent(t *testing.T) {
	taskID := bson.NewObjectID()
	svc := &mockService{
		reorderSubtaskFn: func(_ context.Context, id string, order int) error {
			assert.Equal(t, taskID.Hex(), id)
			assert.Equal(t, 2, order)
			return nil
		},
	}

	app := setupTestApp(svc)
	body, err := json.Marshal(ReorderRequest{Order: 2})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/"+taskID.Hex()+"/reorder", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestHandler_Reorder_InvalidJSON(t *testing.T) {
	svc := &mockService{}
	app := setupTestApp(svc)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/"+bson.NewObjectID().Hex()+"/reorder", bytes.NewReader([]byte("bad")))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHandler_Get_Error(t *testing.T) {
	svc := &mockService{
		getByIDFn: func(_ context.Context, _ string) (*model.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}

	app := setupTestAppWithErrorHandler(svc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+bson.NewObjectID().Hex(), nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestHandler_Update_InvalidJSON(t *testing.T) {
	svc := &mockService{}
	app := setupTestApp(svc)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/"+bson.NewObjectID().Hex(), bytes.NewReader([]byte("bad")))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHandler_ToResponse_WithParentAndBlockedBy(t *testing.T) {
	parentID := bson.NewObjectID()
	blockerA := bson.NewObjectID()
	blockerB := bson.NewObjectID()
	assignee := "user-1"

	tk := sampleTask()
	tk.ParentTaskID = &parentID
	tk.BlockedBy = []bson.ObjectID{blockerA, blockerB}
	tk.AssigneeID = &assignee

	resp := toResponse(tk)
	assert.Equal(t, parentID.Hex(), resp.ParentTaskID)
	assert.Len(t, resp.BlockedBy, 2)
	assert.Equal(t, blockerA.Hex(), resp.BlockedBy[0])
	assert.Equal(t, blockerB.Hex(), resp.BlockedBy[1])
	assert.NotNil(t, resp.AssigneeID)
	assert.Equal(t, "user-1", *resp.AssigneeID)
}
