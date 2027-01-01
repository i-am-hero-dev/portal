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
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockStaleSvc implements agent.StaleDetectionService for handler tests.
type mockStaleSvc struct {
	detectResult    *model.StaleDetectionResult
	detectErr       error
	countResult     int
	countErr        error
	snoozeErr       error
	listStaleResult []model.StaleTaskInfo
	listStaleErr    error
}

func (m *mockStaleSvc) DetectStale(_ context.Context, _, _ string) (*model.StaleDetectionResult, error) {
	return m.detectResult, m.detectErr
}

func (m *mockStaleSvc) DetectStaleAllProjects(_ context.Context) ([]model.StaleDetectionResult, error) {
	return nil, nil
}

func (m *mockStaleSvc) ClearStaleFlag(_ context.Context, _ string) error { return nil }

func (m *mockStaleSvc) SnoozeTask(_ context.Context, _ string) error {
	return m.snoozeErr
}

func (m *mockStaleSvc) GetStaleCount(_ context.Context, _ string) (int, error) {
	return m.countResult, m.countErr
}

func (m *mockStaleSvc) ListStaleTasks(_ context.Context, _ string) ([]model.StaleTaskInfo, error) {
	return m.listStaleResult, m.listStaleErr
}

// setupStaleApp creates a Fiber app with the StaleHandler registered and
// tenant injection from X-Tenant-ID header.
func setupStaleApp(svc *mockStaleSvc) *fiber.App {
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
	NewStaleHandler(svc, zap.NewNop()).RegisterRoutes(app)
	return app
}

func TestGetStaleTasks_ReturnsList(t *testing.T) {
	svc := &mockStaleSvc{
		listStaleResult: []model.StaleTaskInfo{
			{TaskKey: "T-1", Title: "Task 1", Status: "in_progress", DaysSinceLastChange: 10},
			{TaskKey: "T-2", Title: "Task 2", Status: "todo", DaysSinceLastChange: 20},
			{TaskKey: "T-3", Title: "Task 3", Status: "review", DaysSinceLastChange: 8},
		},
	}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/stale?projectId=abc123", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result StaleListResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, 3, result.TotalCount)
	require.Len(t, result.Tasks, 3)
	assert.Equal(t, "T-1", result.Tasks[0].TaskKey)
}

func TestGetStaleTasks_MissingProjectID_Returns422(t *testing.T) {
	svc := &mockStaleSvc{}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/stale", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestGetStaleCount_ReturnsCount(t *testing.T) {
	svc := &mockStaleSvc{countResult: 5}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/stale/count?projectId=abc123", nil)
	req.Header.Set("X-Tenant-ID", "test-tenant")

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result StaleCountResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, 5, result.Count)
}

func TestGetStaleCount_MissingProjectID_Returns422(t *testing.T) {
	svc := &mockStaleSvc{}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/stale/count", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

func TestSnooze_Returns200(t *testing.T) {
	svc := &mockStaleSvc{}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/stale/abc123/snooze", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestSnooze_ServiceError_Returns500(t *testing.T) {
	svc := &mockStaleSvc{snoozeErr: assert.AnError}
	app := setupStaleApp(svc)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/stale/abc123/snooze", nil)

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
