package view

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestGetPlanReviewPage_Returns200(t *testing.T) {
	svc := &mockReviewSvc{reviewData: sampleReviewData()}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/plan/review", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestGetPlanReviewPage_NoPlan_Returns404(t *testing.T) {
	svc := &mockReviewSvc{reviewErr: agent.ErrPlanningRunNotFound}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/plan/review", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestGetPlanReviewPage_InvalidID_Returns422(t *testing.T) {
	app := setupViewApp(&mockReviewSvc{}, nil)

	req := httptest.NewRequest(http.MethodGet, "/tasks/bad-id/plan/review", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestTriggerPlanning_Returns200_WithIndicator(t *testing.T) {
	now := utc.Now()
	svc := &mockPlanningSvc{
		triggerRun: &model.PlanningRun{
			ID: bson.NewObjectID(), Status: model.PlanningStatusQueued,
			SubtaskCount: 0, CreatedAt: now, UpdatedAt: now,
		},
	}
	app := setupViewApp(&mockReviewSvc{}, svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestTriggerPlanning_FreeTier_Returns403(t *testing.T) {
	svc := &mockPlanningSvc{triggerErr: agent.ErrPlanningForbidden}
	app := setupViewApp(&mockReviewSvc{}, svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestTriggerPlanning_NilService_Returns503(t *testing.T) {
	// planningSvc is nil — simulates Temporal not configured.
	app := setupViewApp(&mockReviewSvc{}, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/tasks/"+taskID.Hex()+"/plan", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestPlanningStatus_Returns200(t *testing.T) {
	svc := &mockPlanningSvc{
		statusRun: &model.PlanningRun{
			ID: bson.NewObjectID(), Status: model.PlanningStatusAnalyzing,
			SubtaskCount: 3,
		},
	}
	app := setupViewApp(&mockReviewSvc{}, svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/planning-status", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestPlanningStatus_NoPlan_Returns404(t *testing.T) {
	svc := &mockPlanningSvc{statusErr: agent.ErrPlanningRunNotFound}
	app := setupViewApp(&mockReviewSvc{}, svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/planning-status", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestEditForm_Returns200(t *testing.T) {
	svc := &mockReviewSvc{reviewData: sampleReviewData()}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/plan/subtasks/1/edit", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestViewCard_Returns200(t *testing.T) {
	svc := &mockReviewSvc{reviewData: sampleReviewData()}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/plan/subtasks/1/card", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestEditForm_SubtaskNotFound_Returns404(t *testing.T) {
	svc := &mockReviewSvc{reviewData: sampleReviewData()}
	app := setupViewApp(svc, nil)

	taskID := bson.NewObjectID()
	// Order 99 does not exist in sample data.
	req := httptest.NewRequest(http.MethodGet, "/tasks/"+taskID.Hex()+"/plan/subtasks/99/edit", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
