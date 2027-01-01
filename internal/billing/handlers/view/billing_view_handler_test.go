// Package view_test contains tests for billing view handlers.
// Tests verify HTML rendering of the subscription page with correct tier data.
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

	"iamhero.dev/internal/billing"
	viewhandler "iamhero.dev/internal/billing/handlers/view"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockBillingService implements billing.Service for view handler tests.
type mockBillingService struct {
	getSubscriptionFn func(ctx context.Context) (*model.Subscription, error)
	getTierLimitsFn   func(ctx context.Context) (*model.TierLimits, error)
	checkProjectFn    func(ctx context.Context) error
	changeTierFn      func(ctx context.Context, tier model.Tier) (*model.Subscription, error)
	countProjectsFn   func(ctx context.Context) (int64, error)
}

func (m *mockBillingService) GetSubscription(ctx context.Context) (*model.Subscription, error) {
	if m.getSubscriptionFn != nil {
		return m.getSubscriptionFn(ctx)
	}
	return nil, errors.New("not implemented")
}

func (m *mockBillingService) GetTierLimits(ctx context.Context) (*model.TierLimits, error) {
	if m.getTierLimitsFn != nil {
		return m.getTierLimitsFn(ctx)
	}
	return nil, errors.New("not implemented")
}

func (m *mockBillingService) CheckProjectLimit(ctx context.Context) error {
	if m.checkProjectFn != nil {
		return m.checkProjectFn(ctx)
	}
	return nil
}

func (m *mockBillingService) ChangeTier(ctx context.Context, tier model.Tier) (*model.Subscription, error) {
	if m.changeTierFn != nil {
		return m.changeTierFn(ctx, tier)
	}
	return nil, errors.New("not implemented")
}

func (m *mockBillingService) CountProjects(ctx context.Context) (int64, error) {
	if m.countProjectsFn != nil {
		return m.countProjectsFn(ctx)
	}
	return 0, nil
}

var _ billing.Service = (*mockBillingService)(nil)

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

func newTestApp(svc billing.Service) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "test-tenant"))
		return c.Next()
	})
	h := viewhandler.New(svc, zap.NewNop())
	h.RegisterRoutes(app)
	return app
}

func TestSubscription_Success(t *testing.T) {
	svc := &mockBillingService{
		getSubscriptionFn: func(_ context.Context) (*model.Subscription, error) {
			return &model.Subscription{
				ID:        bson.NewObjectID(),
				TenantID:  "test-tenant",
				Tier:      model.TierFree,
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			}, nil
		},
		countProjectsFn: func(_ context.Context) (int64, error) {
			return 1, nil
		},
	}

	app := newTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/billing", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

func TestSubscription_NotFound(t *testing.T) {
	svc := &mockBillingService{
		getSubscriptionFn: func(_ context.Context) (*model.Subscription, error) {
			return nil, billing.ErrSubscriptionNotFound
		},
	}

	app := newTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/billing", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSubscription_CountProjectsError(t *testing.T) {
	svc := &mockBillingService{
		getSubscriptionFn: func(_ context.Context) (*model.Subscription, error) {
			return &model.Subscription{
				ID:       bson.NewObjectID(),
				TenantID: "test-tenant",
				Tier:     model.TierFree,
			}, nil
		},
		countProjectsFn: func(_ context.Context) (int64, error) {
			return 0, errors.New("db error")
		},
	}

	app := newTestApp(svc)
	req := httptest.NewRequest(http.MethodGet, "/billing", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
