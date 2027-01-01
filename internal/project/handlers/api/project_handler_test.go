// Package api_test contains integration tests for the project API handler.
// Tests use Fiber's app.Test() method with a mock service to verify HTTP behavior,
// including request parsing, response formatting, and error mapping.
package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/handlers/api"
	"iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockService implements project.Service using function fields.
// This pattern allows each test to inject only the behavior it needs
// without requiring a full mock implementation for every method.
type mockService struct {
	createFn  func(ctx context.Context, input *project.CreateInput) (*model.Project, error)
	listFn    func(ctx context.Context) ([]*model.Project, error)
	getByIDFn func(ctx context.Context, id string) (*model.Project, error)
	updateFn  func(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error)
	deleteFn  func(ctx context.Context, id string) error
}

func (m *mockService) Create(ctx context.Context, input *project.CreateInput) (*model.Project, error) {
	return m.createFn(ctx, input)
}

func (m *mockService) List(ctx context.Context) ([]*model.Project, error) {
	return m.listFn(ctx)
}

func (m *mockService) GetByID(ctx context.Context, id string) (*model.Project, error) {
	return m.getByIDFn(ctx, id)
}

func (m *mockService) Update(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error) {
	return m.updateFn(ctx, id, input)
}

func (m *mockService) Delete(ctx context.Context, id string) error {
	return m.deleteFn(ctx, id)
}

func (m *mockService) SetStuckAfter(_ context.Context, _ string, _ int) error { return nil }

func (m *mockService) UpdateWorkflow(_ context.Context, _ string, _ *taskmodel.StatusWorkflow) error {
	return nil
}

// tenantMiddleware injects a tenant ID into the request context.
// This simulates the RequireAuth middleware behavior for tests so handlers
// that rely on tenant context can run without a real auth session.
func tenantMiddleware(tenantID string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), tenantID))
		return c.Next()
	}
}

// testErrorHandler replicates the hub.go error handler so that domain errors
// (errx.Error) are mapped to their correct HTTP status codes in tests.
func testErrorHandler(log *zap.Logger) fiber.ErrorHandler {
	return func(c fiber.Ctx, err error) error {
		code := http.StatusInternalServerError
		msg := "internal server error"

		var domainErr *errx.Error
		var fiberErr *fiber.Error

		switch {
		case errors.As(err, &domainErr):
			code = errx.HTTPStatus(err)
			msg = domainErr.Error()
		case errors.As(err, &fiberErr):
			code = fiberErr.Code
			msg = fiberErr.Message
		}

		_ = log // logger available for future use (e.g. unexpected 500s)
		return c.Status(code).JSON(fiber.Map{"error": fiber.Map{"message": msg}})
	}
}

// newTestApp builds a minimal Fiber application wired with the mock service.
// The tenant middleware ensures handlers receive a valid tenant context without
// going through real authentication.
func newTestApp(svc project.Service) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler(zap.NewNop())})
	app.Use(tenantMiddleware("test-tenant"))
	h := api.New(svc, zap.NewNop())
	h.RegisterRoutes(app)
	return app
}

// sampleProject returns a predictable Project fixture used across multiple tests.
func sampleProject() *model.Project {
	return &model.Project{
		ID:          bson.NewObjectID(),
		TenantID:    "test-tenant",
		Name:        "My Project",
		Description: "A test project",
		Settings:    model.Settings{},
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
}

// doRequest is a thin helper that executes an HTTP request against the test app
// and returns the response for assertions.
func doRequest(t *testing.T, app *fiber.App, method, path, body string) *http.Response {
	t.Helper()

	var reqBody io.Reader
	if body != "" {
		reqBody = strings.NewReader(body)
	}

	req := httptest.NewRequest(method, path, reqBody)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	return resp
}

// TestCreate_Success verifies that a valid POST /api/projects request returns
// HTTP 201 and a response body containing the created project's name.
func TestCreate_Success(t *testing.T) {
	p := sampleProject()
	svc := &mockService{
		createFn: func(_ context.Context, _ *project.CreateInput) (*model.Project, error) {
			return p, nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodPost, "/api/projects", `{"name":"My Project","description":"A test project"}`)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusCreated, resp.StatusCode)

	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	data, ok := result["data"].(map[string]any)
	require.True(t, ok, "expected 'data' key in response")
	assert.Equal(t, "My Project", data["name"])
}

// TestCreate_InvalidJSON verifies that a malformed request body returns HTTP 400.
func TestCreate_InvalidJSON(t *testing.T) {
	svc := &mockService{}
	app := newTestApp(svc)

	resp := doRequest(t, app, http.MethodPost, "/api/projects", `{not valid json}`)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestCreate_ServiceError verifies that a validation error from the service
// (e.g. missing project name) is surfaced as HTTP 422.
func TestCreate_ServiceError(t *testing.T) {
	svc := &mockService{
		createFn: func(_ context.Context, _ *project.CreateInput) (*model.Project, error) {
			return nil, project.ErrProjectNameRequired
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodPost, "/api/projects", `{"name":""}`)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

// TestList_Success verifies that GET /api/projects returns HTTP 200 and a non-empty
// data array when the service returns projects.
func TestList_Success(t *testing.T) {
	projects := []*model.Project{sampleProject(), sampleProject()}
	svc := &mockService{
		listFn: func(_ context.Context) ([]*model.Project, error) {
			return projects, nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/api/projects", "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	data, ok := result["data"].([]any)
	require.True(t, ok, "expected 'data' to be an array")
	assert.Len(t, data, 2)
}

// TestList_Empty verifies that GET /api/projects returns HTTP 200 with an empty
// array (not null) when no projects exist for the tenant.
func TestList_Empty(t *testing.T) {
	svc := &mockService{
		listFn: func(_ context.Context) ([]*model.Project, error) {
			return []*model.Project{}, nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/api/projects", "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	data, ok := result["data"].([]any)
	require.True(t, ok, "expected 'data' to be an array")
	assert.Empty(t, data)
}

// TestGet_Success verifies that GET /api/projects/:id returns HTTP 200
// and the correct project in the response body.
func TestGet_Success(t *testing.T) {
	p := sampleProject()
	id := p.ID.Hex()

	svc := &mockService{
		getByIDFn: func(_ context.Context, gotID string) (*model.Project, error) {
			assert.Equal(t, id, gotID)
			return p, nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/api/projects/"+id, "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	data, ok := result["data"].(map[string]any)
	require.True(t, ok, "expected 'data' key in response")
	assert.Equal(t, "My Project", data["name"])
}

// TestGet_NotFound verifies that when the service returns ErrProjectNotFound,
// the handler surfaces HTTP 404.
func TestGet_NotFound(t *testing.T) {
	svc := &mockService{
		getByIDFn: func(_ context.Context, _ string) (*model.Project, error) {
			return nil, project.ErrProjectNotFound
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/api/projects/"+bson.NewObjectID().Hex(), "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// TestUpdate_Success verifies that PUT /api/projects/:id with a valid body
// returns HTTP 200 and the updated project data.
func TestUpdate_Success(t *testing.T) {
	p := sampleProject()
	newName := "Updated Name"
	p.Name = newName
	id := p.ID.Hex()

	svc := &mockService{
		updateFn: func(_ context.Context, gotID string, _ *project.UpdateInput) (*model.Project, error) {
			assert.Equal(t, id, gotID)
			return p, nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodPut, "/api/projects/"+id, `{"name":"Updated Name"}`)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	data, ok := result["data"].(map[string]any)
	require.True(t, ok, "expected 'data' key in response")
	assert.Equal(t, "Updated Name", data["name"])
}

// TestUpdate_InvalidJSON verifies that a malformed request body to PUT returns HTTP 400.
func TestUpdate_InvalidJSON(t *testing.T) {
	svc := &mockService{}
	app := newTestApp(svc)

	resp := doRequest(t, app, http.MethodPut, "/api/projects/"+bson.NewObjectID().Hex(), `{bad json`)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestDelete_Success verifies that DELETE /api/projects/:id returns HTTP 204
// with no response body on successful deletion.
func TestDelete_Success(t *testing.T) {
	id := bson.NewObjectID().Hex()

	svc := &mockService{
		deleteFn: func(_ context.Context, gotID string) error {
			assert.Equal(t, id, gotID)
			return nil
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodDelete, "/api/projects/"+id, "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

// TestDelete_NotFound verifies that when the service returns an error during
// deletion (e.g. project not found), the handler returns HTTP 404.
func TestDelete_NotFound(t *testing.T) {
	svc := &mockService{
		deleteFn: func(_ context.Context, _ string) error {
			return project.ErrProjectNotFound
		},
	}

	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodDelete, "/api/projects/"+bson.NewObjectID().Hex(), "")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func (m *mockService) MarkReviewed(_ context.Context, _ string) (*model.Project, error) {
	return nil, nil
}

func (m *mockService) Areas(_ context.Context) ([]string, error) { return nil, nil }

func (m *mockService) ProjectIDsInAreas(_ context.Context, _ []string) ([]bson.ObjectID, error) {
	return nil, nil
}

func (m *mockService) AreaCounts(_ context.Context) ([]project.AreaCount, error) { return nil, nil }

func (m *mockService) RenameArea(_ context.Context, _, _ string) (int, error) { return 0, nil }
