package api

import (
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

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// mockPlanningSvc implements agent.PlanningService for handler tests.
type mockPlanningSvc struct {
	triggerRun *model.PlanningRun
	triggerErr error
	statusRun  *model.PlanningRun
	statusErr  error
}

func (m *mockPlanningSvc) TriggerPlanning(_ context.Context, _ *model.PlanningTriggerInput) (*model.PlanningRun, error) {
	return m.triggerRun, m.triggerErr
}

func (m *mockPlanningSvc) GetPlanningStatus(_ context.Context, _ bson.ObjectID) (*model.PlanningRun, error) {
	return m.statusRun, m.statusErr
}

// setupPlanningApp creates a Fiber app with the PlanningHandler registered.
func setupPlanningApp(svc *mockPlanningSvc) *fiber.App {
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
	NewPlanningHandler(svc, zap.NewNop()).RegisterRoutes(app)
	return app
}

func TestTriggerPlanning_Returns201(t *testing.T) {
	now := utc.Now()
	runID := bson.NewObjectID()

	svc := &mockPlanningSvc{
		triggerRun: &model.PlanningRun{
			ID:         runID,
			Status:     model.PlanningStatusQueued,
			WorkflowID: "run-123",
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	}
	app := setupPlanningApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusCreated, resp.StatusCode)

	var result PlanningTriggerResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, runID.Hex(), result.PlanningRunID)
	assert.Equal(t, "queued", result.Status)
	assert.Equal(t, "run-123", result.WorkflowID)
}

func TestTriggerPlanning_InvalidID_Returns422(t *testing.T) {
	app := setupPlanningApp(&mockPlanningSvc{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/not-a-valid-id/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestTriggerPlanning_FreeTier_Returns403(t *testing.T) {
	svc := &mockPlanningSvc{triggerErr: agent.ErrPlanningForbidden}
	app := setupPlanningApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestTriggerPlanning_ActiveRun_Returns409(t *testing.T) {
	svc := &mockPlanningSvc{triggerErr: agent.ErrPlanningAlreadyActive}
	app := setupPlanningApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+taskID.Hex()+"/plan", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestGetPlanningStatus_Returns200(t *testing.T) {
	now := utc.Now()
	runID := bson.NewObjectID()

	svc := &mockPlanningSvc{
		statusRun: &model.PlanningRun{
			ID:           runID,
			Status:       model.PlanningStatusAnalyzing,
			SubtaskCount: 3,
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
	app := setupPlanningApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+taskID.Hex()+"/planning-status", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result PlanningStatusResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, runID.Hex(), result.PlanningRunID)
	assert.Equal(t, "analyzing", result.Status)
	assert.Equal(t, 3, result.SubtaskCount)
}

func TestGetPlanningStatus_NoPlan_Returns404(t *testing.T) {
	svc := &mockPlanningSvc{statusErr: agent.ErrPlanningRunNotFound}
	app := setupPlanningApp(svc)

	taskID := bson.NewObjectID()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+taskID.Hex()+"/planning-status", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
