package api

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// mockService implements task.Service for handler tests.
type mockService struct {
	createFn         func(ctx context.Context, input *task.CreateInput) (*model.Task, error)
	getByIDFn        func(ctx context.Context, id string) (*model.Task, error)
	getByKeyFn       func(ctx context.Context, key string) (*model.Task, error)
	listFn           func(ctx context.Context, projectID string) ([]*model.Task, error)
	listSubtasksFn   func(ctx context.Context, parentID string) ([]*model.Task, error)
	updateFn         func(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error)
	reorderSubtaskFn func(ctx context.Context, taskID string, newOrder int) error
	deleteFn         func(ctx context.Context, id string) error
}

func (m *mockService) Create(ctx context.Context, input *task.CreateInput) (*model.Task, error) {
	if m.createFn == nil {
		panic("mockService.createFn is nil — set it in the test")
	}
	return m.createFn(ctx, input)
}

func (m *mockService) GetByID(ctx context.Context, id string) (*model.Task, error) {
	if m.getByIDFn == nil {
		panic("mockService.getByIDFn is nil — set it in the test")
	}
	return m.getByIDFn(ctx, id)
}

func (m *mockService) GetByKey(ctx context.Context, key string) (*model.Task, error) {
	if m.getByKeyFn == nil {
		panic("mockService.getByKeyFn is nil — set it in the test")
	}
	return m.getByKeyFn(ctx, key)
}

func (m *mockService) List(ctx context.Context, projectID string) ([]*model.Task, error) {
	if m.listFn == nil {
		panic("mockService.listFn is nil — set it in the test")
	}
	return m.listFn(ctx, projectID)
}

func (m *mockService) Update(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error) {
	if m.updateFn == nil {
		panic("mockService.updateFn is nil — set it in the test")
	}
	return m.updateFn(ctx, id, input)
}

func (m *mockService) ListSubtasks(ctx context.Context, parentID string) ([]*model.Task, error) {
	if m.listSubtasksFn == nil {
		return nil, nil
	}
	return m.listSubtasksFn(ctx, parentID)
}

func (m *mockService) ReorderSubtask(ctx context.Context, taskID string, newOrder int) error {
	if m.reorderSubtaskFn == nil {
		return nil
	}
	return m.reorderSubtaskFn(ctx, taskID, newOrder)
}

func (m *mockService) Delete(ctx context.Context, id string) error {
	if m.deleteFn == nil {
		panic("mockService.deleteFn is nil — set it in the test")
	}
	return m.deleteFn(ctx, id)
}

func (m *mockService) AddReference(_ context.Context, _, _, _ string) (*model.Reference, error) {
	return nil, nil
}

func (m *mockService) RemoveReference(_ context.Context, _, _ string) error {
	return nil
}

// errorResponse is a typed struct used by the test error handler to avoid fiber.Map.
type errorResponse struct {
	Error string `json:"error"`
}

func tenantMiddleware(tenantID string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), tenantID))
		return c.Next()
	}
}

func setupTestApp(svc task.Service) *fiber.App {
	app := fiber.New()
	app.Use(tenantMiddleware("test-tenant"))
	h := New(svc, zap.NewNop())
	h.RegisterRoutes(app)
	return app
}

// setupTestAppWithErrorHandler creates a test app with a custom error handler
// that maps errx domain errors to proper HTTP status codes.
func setupTestAppWithErrorHandler(svc task.Service) *fiber.App {
	app := fiber.New(fiber.Config{
		ErrorHandler: func(c fiber.Ctx, err error) error {
			var e *errx.Error
			if errors.As(err, &e) {
				code := errx.HTTPStatus(e)
				return c.Status(code).JSON(errorResponse{Error: e.Error()})
			}
			var fe *fiber.Error
			if errors.As(err, &fe) {
				return c.Status(fe.Code).JSON(errorResponse{Error: fe.Message})
			}
			return c.Status(500).JSON(errorResponse{Error: err.Error()})
		},
	})
	app.Use(tenantMiddleware("test-tenant"))
	New(svc, zap.NewNop()).RegisterRoutes(app)
	return app
}

func sampleTask() *model.Task {
	now := utc.Now()
	return &model.Task{
		ID:        bson.NewObjectID(),
		TenantID:  "test-tenant",
		ProjectID: bson.NewObjectID(),
		Key:       "HERO-1",
		Number:    1,
		Title:     "Sample task",
		Status:    model.StatusTodo,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func (m *mockService) SetTag(_ context.Context, _, _, _ string) (*model.Task, error) { return nil, nil }

func (m *mockService) RemoveTag(_ context.Context, _, _ string) (*model.Task, error) { return nil, nil }

func (m *mockService) DescriptionHistory(_ context.Context, _ string) ([]*model.DescriptionChange, error) {
	return nil, nil
}

func (m *mockService) WorkingSet(_ context.Context, _ time.Time) ([]*model.Task, error) {
	return nil, nil
}

func (m *mockService) SubtaskCounts(_ context.Context, _ []string) (map[string]model.SubtaskCount, error) {
	return map[string]model.SubtaskCount{}, nil
}

func (m *mockService) ProjectStepCounts(_ context.Context, _ []string) (map[string]model.SubtaskCount, error) {
	return map[string]model.SubtaskCount{}, nil
}

func (m *mockService) Claim(_ context.Context, _ string, _ time.Duration) (*model.Task, error) {
	return nil, nil
}

func (m *mockService) ClaimWaiting(_ context.Context, _ string, _ time.Duration, _ string) (*model.Task, error) {
	return nil, nil
}

func (m *mockService) Release(_ context.Context, _ string) (*model.Task, error) { return nil, nil }

func (m *mockService) RenewClaimFromSession(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (m *mockService) ReleaseHeldBy(_ context.Context, _, _ string) (*model.Task, error) {
	return nil, nil
}
