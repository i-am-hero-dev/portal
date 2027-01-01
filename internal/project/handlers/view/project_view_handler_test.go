// Package view_test contains tests for project view handlers.
// Tests verify HTML rendering, HTMX headers, and error handling for
// project CRUD pages.
package view_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	viewhandler "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockProjectService implements project.Service for view handler tests.
type mockProjectService struct {
	createFn  func(ctx context.Context, input *project.CreateInput) (*model.Project, error)
	listFn    func(ctx context.Context) ([]*model.Project, error)
	getByIDFn func(ctx context.Context, id string) (*model.Project, error)
	updateFn  func(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error)
	deleteFn  func(ctx context.Context, id string) error
}

func (m *mockProjectService) Create(ctx context.Context, input *project.CreateInput) (*model.Project, error) {
	if m.createFn != nil {
		return m.createFn(ctx, input)
	}
	return nil, errors.New("not implemented")
}

func (m *mockProjectService) List(ctx context.Context) ([]*model.Project, error) {
	if m.listFn != nil {
		return m.listFn(ctx)
	}
	return nil, nil
}

func (m *mockProjectService) GetByID(ctx context.Context, id string) (*model.Project, error) {
	if m.getByIDFn != nil {
		return m.getByIDFn(ctx, id)
	}
	return nil, errors.New("not implemented")
}

func (m *mockProjectService) Update(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error) {
	if m.updateFn != nil {
		return m.updateFn(ctx, id, input)
	}
	return nil, errors.New("not implemented")
}

func (m *mockProjectService) Delete(ctx context.Context, id string) error {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, id)
	}
	return nil
}

func (m *mockProjectService) SetStuckAfter(_ context.Context, _ string, _ int) error { return nil }

func (m *mockProjectService) UpdateWorkflow(_ context.Context, _ string, _ *taskmodel.StatusWorkflow) error {
	return nil
}

var _ project.Service = (*mockProjectService)(nil)

// mockGitHubService implements github.Service for view handler tests.
func testErrorHandler() fiber.ErrorHandler {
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

		return c.Status(code).SendString(msg)
	}
}

// tenantMiddleware injects a tenant ID into the request context.
func tenantMiddleware(tenantID string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), tenantID))
		return c.Next()
	}
}

// newTestApp creates a Fiber app with the project view handler registered.
func newTestApp(svc project.Service) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))
	h := viewhandler.New(svc, zap.NewNop())
	h.RegisterRoutes(app)
	return app
}

// sampleProject returns a test project fixture.
func sampleProject() *model.Project {
	return &model.Project{
		ID:          bson.NewObjectID(),
		TenantID:    "test-tenant",
		Name:        "Test Project",
		Description: "A test project",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
}

// doRequest executes a request and returns the response.
func doRequest(t *testing.T, app *fiber.App, method, path string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	return resp
}

// --- Project List ---

func TestList_Success(t *testing.T) {
	svc := &mockProjectService{
		listFn: func(_ context.Context) ([]*model.Project, error) {
			return []*model.Project{sampleProject()}, nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestList_ServiceError(t *testing.T) {
	svc := &mockProjectService{
		listFn: func(_ context.Context) ([]*model.Project, error) {
			return nil, errors.New("db error")
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// --- Create Form ---

func TestCreateForm_Renders(t *testing.T) {
	app := newTestApp(&mockProjectService{})
	resp := doRequest(t, app, http.MethodGet, "/projects/new")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

// --- Project Detail ---

func TestDetail_Success(t *testing.T) {
	p := sampleProject()
	svc := &mockProjectService{
		getByIDFn: func(_ context.Context, id string) (*model.Project, error) {
			assert.Equal(t, p.ID.Hex(), id)
			return p, nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex())
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestDetail_NotFound(t *testing.T) {
	svc := &mockProjectService{
		getByIDFn: func(_ context.Context, _ string) (*model.Project, error) {
			return nil, project.ErrProjectNotFound
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects/"+bson.NewObjectID().Hex())
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestDetail_DeletedProject_Returns404(t *testing.T) {
	now := time.Now().UTC()
	p := sampleProject()
	p.DeletedAt = &now

	svc := &mockProjectService{
		getByIDFn: func(_ context.Context, _ string) (*model.Project, error) {
			return p, nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex())
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// --- Edit Form ---

func TestEditForm_Success(t *testing.T) {
	p := sampleProject()
	svc := &mockProjectService{
		getByIDFn: func(_ context.Context, _ string) (*model.Project, error) {
			return p, nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/edit")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestEditForm_DeletedProject_Returns404(t *testing.T) {
	now := time.Now().UTC()
	p := sampleProject()
	p.DeletedAt = &now

	svc := &mockProjectService{
		getByIDFn: func(_ context.Context, _ string) (*model.Project, error) {
			return p, nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/edit")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// --- Delete ---

func TestDelete_Success(t *testing.T) {
	id := bson.NewObjectID().Hex()
	svc := &mockProjectService{
		deleteFn: func(_ context.Context, gotID string) error {
			assert.Equal(t, id, gotID)
			return nil
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodDelete, "/projects/"+id)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/projects", resp.Header.Get("HX-Redirect"))
}

func TestDelete_NotFound(t *testing.T) {
	svc := &mockProjectService{
		deleteFn: func(_ context.Context, _ string) error {
			return project.ErrProjectNotFound
		},
	}
	app := newTestApp(svc)
	resp := doRequest(t, app, http.MethodDelete, "/projects/"+bson.NewObjectID().Hex())
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func (m *mockProjectService) MarkReviewed(_ context.Context, _ string) (*model.Project, error) {
	return nil, nil
}

func (m *mockProjectService) Areas(_ context.Context) ([]string, error) { return nil, nil }

func (m *mockProjectService) ProjectIDsInAreas(_ context.Context, _ []string) ([]bson.ObjectID, error) {
	return nil, nil
}

func (m *mockProjectService) AreaCounts(_ context.Context) ([]project.AreaCount, error) {
	return nil, nil
}

func (m *mockProjectService) RenameArea(_ context.Context, _, _ string) (int, error) { return 0, nil }
