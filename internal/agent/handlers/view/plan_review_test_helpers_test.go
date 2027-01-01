package view

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockReviewSvc implements agent.PlanReviewService for view handler tests.
type mockReviewSvc struct {
	reviewData *model.PlanReviewData
	reviewErr  error
	approveRes *model.PlanApprovalResult
	approveErr error
	rejectErr  error
	updateErr  error
	removeErr  error
	addErr     error
}

func (m *mockReviewSvc) GetPlanForReview(_ context.Context, _ bson.ObjectID) (*model.PlanReviewData, error) {
	return m.reviewData, m.reviewErr
}

func (m *mockReviewSvc) UpdateSubtask(_ context.Context, _ bson.ObjectID, _ int, _ *model.SubtaskUpdate) error {
	return m.updateErr
}

func (m *mockReviewSvc) RemoveSubtask(_ context.Context, _ bson.ObjectID, _ int) error {
	return m.removeErr
}

func (m *mockReviewSvc) AddSubtask(_ context.Context, _ bson.ObjectID, _ *model.PlanSubtask) error {
	return m.addErr
}

func (m *mockReviewSvc) ApprovePlan(_ context.Context, _ bson.ObjectID) (*model.PlanApprovalResult, error) {
	return m.approveRes, m.approveErr
}

func (m *mockReviewSvc) RejectPlan(_ context.Context, _ bson.ObjectID) error {
	return m.rejectErr
}

// mockPlanningSvc implements agent.PlanningService for view handler tests.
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

// setupViewApp creates a Fiber test app with the PlanReviewViewHandler registered.
// The error handler mirrors production: handles both errx.Error and *fiber.Error.
func setupViewApp(reviewSvc *mockReviewSvc, planningSvc *mockPlanningSvc) *fiber.App {
	app := fiber.New(fiber.Config{
		ErrorHandler: func(c fiber.Ctx, err error) error {
			code := errx.HTTPStatus(err)
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				code = fiberErr.Code
			}
			return c.Status(code).JSON(fiber.Map{"error": err.Error()})
		},
	})
	app.Use(func(c fiber.Ctx) error {
		tid := c.Get("X-Tenant-ID")
		if tid != "" {
			c.SetContext(tenant.Set(c.Context(), tid))
		}
		return c.Next()
	})
	var ps agent.PlanningService
	if planningSvc != nil {
		ps = planningSvc
	}
	NewPlanReviewViewHandler(reviewSvc, ps, zap.NewNop()).RegisterRoutes(app)
	return app
}

// sampleReviewData builds a minimal PlanReviewData for happy-path tests.
func sampleReviewData() *model.PlanReviewData {
	return &model.PlanReviewData{
		StoredPlan: &model.StoredPlan{
			ID: bson.NewObjectID(),
			Plan: model.GeneratedPlan{
				Subtasks: []model.PlanSubtask{
					{Order: 1, Title: "Setup", Complexity: model.ComplexityLow, Rationale: "R"},
				},
				SubtaskCount: 1,
			},
		},
		ParentTask:  model.TaskSummary{ID: "t1", Key: "HERO-1", Title: "Test task"},
		PlanningRun: &model.PlanningRun{ID: bson.NewObjectID(), Status: model.PlanningStatusAwaitingApproval},
	}
}
