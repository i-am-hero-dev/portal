package view

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/dockertool"
)

func TestApprovePlan_Returns200(t *testing.T) {
	data := sampleReviewData()
	svc := &mockReviewSvc{
		approveRes: &model.PlanApprovalResult{
			CreatedTaskKeys: []string{"HERO-101", "HERO-102"},
			ParentTaskKey:   "HERO-1",
			SubtaskCount:    2,
		},
	}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := data.StoredPlan.ID.Hex()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID+"/approve", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestApprovePlan_ServiceError_Returns500(t *testing.T) {
	svc := &mockReviewSvc{approveErr: assert.AnError}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/approve", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestApprovePlan_InvalidPlanID_Returns422(t *testing.T) {
	app := setupViewApp(&mockReviewSvc{}, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/bad-id/approve", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestRejectPlan_Returns200(t *testing.T) {
	svc := &mockReviewSvc{}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/reject", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestRejectPlan_NotFound_Returns404(t *testing.T) {
	svc := &mockReviewSvc{rejectErr: agent.ErrPlanningRunNotFound}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/reject", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestUpdateSubtask_Returns200(t *testing.T) {
	data := sampleReviewData()
	svc := &mockReviewSvc{reviewData: data}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := data.StoredPlan.ID.Hex()
	body := "title=Updated+Title&description=New+desc&complexity=medium"
	req := httptest.NewRequest(http.MethodPatch, "/tasks/"+taskID.Hex()+"/plan/"+planID+"/subtasks/1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestUpdateSubtask_ServiceError_Returns500(t *testing.T) {
	svc := &mockReviewSvc{updateErr: assert.AnError}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	body := "title=Updated"
	req := httptest.NewRequest(http.MethodPatch, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/subtasks/1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestUpdateSubtask_InvalidOrder_Returns422(t *testing.T) {
	app := setupViewApp(&mockReviewSvc{}, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPatch, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/subtasks/abc", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestRemoveSubtask_Returns200(t *testing.T) {
	svc := &mockReviewSvc{}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodDelete, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/subtasks/2", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestRemoveSubtask_InvalidOrder_Returns422(t *testing.T) {
	app := setupViewApp(&mockReviewSvc{}, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodDelete, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/subtasks/xyz", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestAddSubtask_Returns200(t *testing.T) {
	data := sampleReviewData()
	svc := &mockReviewSvc{reviewData: data}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := data.StoredPlan.ID.Hex()
	body := "title=New+subtask&description=Details"
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID+"/subtasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestAddSubtask_ServiceError_Returns500(t *testing.T) {
	svc := &mockReviewSvc{addErr: assert.AnError}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	planID := bson.NewObjectID()
	body := "title=New"
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan/"+planID.Hex()+"/subtasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
