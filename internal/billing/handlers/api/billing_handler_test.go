package api_test

import (
	"context"
	"encoding/json"
	"errors"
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

	"iamhero.dev/internal/billing"
	api "iamhero.dev/internal/billing/handlers/api"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// mockService is a test double for billing.Service. Each method delegates to
// its corresponding function field so individual tests can inject specific
// behaviours without needing a full mock-generation tool.
type mockService struct {
	getSubscriptionFn   func(ctx context.Context) (*model.Subscription, error)
	getTierLimitsFn     func(ctx context.Context) (*model.TierLimits, error)
	checkProjectLimitFn func(ctx context.Context) error
	changeTierFn        func(ctx context.Context, tier model.Tier) (*model.Subscription, error)
	countProjectsFn     func(ctx context.Context) (int64, error)
}

func (m *mockService) GetSubscription(ctx context.Context) (*model.Subscription, error) {
	if m.getSubscriptionFn != nil {
		return m.getSubscriptionFn(ctx)
	}
	return nil, nil
}

func (m *mockService) GetTierLimits(ctx context.Context) (*model.TierLimits, error) {
	if m.getTierLimitsFn != nil {
		return m.getTierLimitsFn(ctx)
	}
	return nil, nil
}

func (m *mockService) CheckProjectLimit(ctx context.Context) error {
	if m.checkProjectLimitFn != nil {
		return m.checkProjectLimitFn(ctx)
	}
	return nil
}

func (m *mockService) ChangeTier(ctx context.Context, tier model.Tier) (*model.Subscription, error) {
	if m.changeTierFn != nil {
		return m.changeTierFn(ctx, tier)
	}
	return nil, nil
}

func (m *mockService) CountProjects(ctx context.Context) (int64, error) {
	if m.countProjectsFn != nil {
		return m.countProjectsFn(ctx)
	}
	return 0, nil
}

// Compile-time assertion: mockService must satisfy billing.Service.
var _ billing.Service = (*mockService)(nil)

// testErrorHandler mirrors the error handler used in hub.go so that domain
// errors are translated to the correct HTTP status codes in tests.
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

		return c.Status(code).JSON(fiber.Map{"error": fiber.Map{"message": msg}})
	}
}

// tenantMiddleware injects a fixed tenantID into every request context so that
// handlers that require tenant isolation work correctly during tests.
func tenantMiddleware(tenantID string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), tenantID))
		return c.Next()
	}
}

// newTestApp builds a minimal Fiber application that wires the billing handler
// with the provided mock service, a no-op logger, a tenant middleware, and the
// shared test error handler.
func newTestApp(svc billing.Service) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))

	h := api.New(svc, zap.NewNop())
	h.RegisterRoutes(app)

	return app
}

// newSubscription is a convenience helper that returns a populated Subscription
// so individual tests do not repeat the same fixture construction.
func newSubscription(tier model.Tier) *model.Subscription {
	return &model.Subscription{
		ID:           bson.NewObjectID(),
		TenantID:     "test-tenant",
		Tier:         tier,
		PreviousTier: model.TierFree,
		ChangedAt:    time.Now().UTC(),
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
}

// TestGetSubscription_Success verifies that a successful service call results
// in a 200 response whose body contains the subscription tier.
func TestGetSubscription_Success(t *testing.T) {
	t.Helper()

	sub := newSubscription(model.TierFree)

	svc := &mockService{
		getSubscriptionFn: func(_ context.Context) (*model.Subscription, error) {
			return sub, nil
		},
	}

	app := newTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/billing/subscription", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))

	data, ok := body["data"].(map[string]any)
	require.True(t, ok, "expected 'data' key in response body")
	assert.Equal(t, string(model.TierFree), data["tier"])
}

// TestGetSubscription_ServiceError verifies that a service-layer failure causes
// the handler to propagate the error, resulting in a 500 response.
func TestGetSubscription_ServiceError(t *testing.T) {
	t.Helper()

	svc := &mockService{
		getSubscriptionFn: func(_ context.Context) (*model.Subscription, error) {
			return nil, errors.New("unexpected storage failure")
		},
	}

	app := newTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/api/billing/subscription", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// TestChangeTier_RouteIsGone: a signed-in user must not be able to raise their
// own plan through the API (HERO-264).
func TestChangeTier_RouteIsGone(t *testing.T) {
	svc := &mockService{
		changeTierFn: func(_ context.Context, _ model.Tier) (*model.Subscription, error) {
			t.Error("the service must not be reached")
			return nil, nil
		},
	}
	app := newTestApp(svc)

	req := httptest.NewRequest(http.MethodPut, "/api/billing/subscription/tier", strings.NewReader(`{"tier":"pro"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.GreaterOrEqual(t, resp.StatusCode, 400)
	assert.NotEqual(t, http.StatusOK, resp.StatusCode)
}

// A member of a shared tenant gets the limits of its owner's plan, nothing
// else of the owner's record.
func TestGetSubscription_SharedTenantHidesTheOwnersRecord(t *testing.T) {
	sub := newSubscription(model.TierPro)
	sub.TenantID = "the-owner"
	app := newTestApp(&mockService{getSubscriptionFn: func(context.Context) (*model.Subscription, error) { return sub, nil }})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/billing/subscription", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	var body struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	keys := make([]string, 0, len(body.Data))
	for k := range body.Data {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{"tier", "limits"}, keys)
	assert.Equal(t, string(model.TierPro), body.Data["tier"])
}
