package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type mockPlanReviewSvc struct {
	reviewData *model.PlanReviewData
	reviewErr  error
	updateErr  error
	removeErr  error
	addErr     error
	approveRes *model.PlanApprovalResult
	approveErr error
	rejectErr  error
}

func (m *mockPlanReviewSvc) GetPlanForReview(_ context.Context, _ bson.ObjectID) (*model.PlanReviewData, error) {
	return m.reviewData, m.reviewErr
}

func (m *mockPlanReviewSvc) UpdateSubtask(_ context.Context, _ bson.ObjectID, _ int, _ *model.SubtaskUpdate) error {
	return m.updateErr
}

func (m *mockPlanReviewSvc) RemoveSubtask(_ context.Context, _ bson.ObjectID, _ int) error {
	return m.removeErr
}

func (m *mockPlanReviewSvc) AddSubtask(_ context.Context, _ bson.ObjectID, _ *model.PlanSubtask) error {
	return m.addErr
}

func (m *mockPlanReviewSvc) ApprovePlan(_ context.Context, _ bson.ObjectID) (*model.PlanApprovalResult, error) {
	return m.approveRes, m.approveErr
}

func (m *mockPlanReviewSvc) RejectPlan(_ context.Context, _ bson.ObjectID) error {
	return m.rejectErr
}

func setupPlanReviewApp(svc *mockPlanReviewSvc) *fiber.App {
	app := fiber.New(fiber.Config{
		ErrorHandler: func(c fiber.Ctx, err error) error {
			return c.Status(errx.HTTPStatus(err)).JSON(fiber.Map{"error": err.Error()})
		},
	})
	app.Use(func(c fiber.Ctx) error {
		tid := c.Get("X-Tenant-ID")
		if tid != "" {
			c.SetContext(tenant.Set(c.Context(), tid))
		}
		return c.Next()
	})
	NewPlanReviewHandler(svc, zap.NewNop()).RegisterRoutes(app)
	return app
}

func TestGetPlan_Returns200(t *testing.T) {
	planID := bson.NewObjectID()
	runID := bson.NewObjectID()
	svc := &mockPlanReviewSvc{
		reviewData: &model.PlanReviewData{
			StoredPlan: &model.StoredPlan{
				ID: planID,
				Plan: model.GeneratedPlan{
					Subtasks: []model.PlanSubtask{
						{Order: 1, Title: "Setup", Complexity: model.ComplexityLow, Rationale: "R"},
					},
					SubtaskCount: 1,
				},
			},
			ParentTask: model.TaskSummary{ID: "t1", Key: "HERO-1", Title: "Plan me"},
			PlanningRun: &model.PlanningRun{
				ID: runID, Status: model.PlanningStatusAwaitingApproval,
			},
		},
	}
	app := setupPlanReviewApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "t")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result PlanReviewResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Len(t, result.Subtasks, 1)
	assert.Equal(t, "HERO-1", result.ParentTask.Key)
}

func TestGetPlan_NoPlan_Returns404(t *testing.T) {
	svc := &mockPlanReviewSvc{reviewErr: agent.ErrPlanningRunNotFound}
	app := setupPlanReviewApp(svc)
	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+taskID.Hex()+"/plan", nil)
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestUpdateSubtask_Returns200(t *testing.T) {
	svc := &mockPlanReviewSvc{}
	app := setupPlanReviewApp(svc)
	planID := bson.NewObjectID()
	body := `{"title":"Updated"}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/tasks/"+planID.Hex()+"/plan/subtasks/1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestRemoveSubtask_Returns200(t *testing.T) {
	svc := &mockPlanReviewSvc{}
	app := setupPlanReviewApp(svc)
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/tasks/"+planID.Hex()+"/plan/subtasks/2", nil)
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestAddSubtask_Returns201(t *testing.T) {
	svc := &mockPlanReviewSvc{}
	app := setupPlanReviewApp(svc)
	planID := bson.NewObjectID()
	body := `{"title":"New","description":"D","complexity":"low","rationale":"R"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+planID.Hex()+"/plan/subtasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
}

func TestApprovePlan_Returns200_WithTaskKeys(t *testing.T) {
	svc := &mockPlanReviewSvc{
		approveRes: &model.PlanApprovalResult{
			CreatedTaskKeys: []string{"HERO-101", "HERO-102"},
			ParentTaskKey:   "HERO-42",
			SubtaskCount:    2,
		},
	}
	app := setupPlanReviewApp(svc)
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+planID.Hex()+"/plan/approve", nil)
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result PlanApprovalResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, []string{"HERO-101", "HERO-102"}, result.CreatedTaskKeys)
	assert.Equal(t, 2, result.SubtaskCount)
}

func TestRejectPlan_Returns200(t *testing.T) {
	svc := &mockPlanReviewSvc{}
	app := setupPlanReviewApp(svc)
	planID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+planID.Hex()+"/plan/reject", nil)
	resp, _ := app.Test(req, dockertool.RequestLimit)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// Suppress unused import warning for utc (used indirectly via model setup).
var _ = utc.Now
