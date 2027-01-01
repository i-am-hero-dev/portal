package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/billing/service"
	eventmodel "iamhero.dev/internal/event/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// mockStorage implements billing.Storage.
type mockStorage struct {
	sub       *model.Subscription
	findErr   error
	createErr error
	updateErr error
}

func (m *mockStorage) FindByTenant(_ context.Context) (*model.Subscription, error) {
	if m.findErr != nil {
		return nil, m.findErr
	}
	if m.sub == nil {
		return nil, billing.ErrSubscriptionNotFound
	}
	return m.sub, nil
}

func (m *mockStorage) Create(_ context.Context, sub *model.Subscription) error {
	if m.createErr != nil {
		return m.createErr
	}
	sub.ID = bson.NewObjectID()
	sub.CreatedAt = utc.Now()
	sub.UpdatedAt = utc.Now()
	m.sub = sub
	return nil
}

func (m *mockStorage) Update(_ context.Context, sub *model.Subscription) error {
	if m.updateErr != nil {
		return m.updateErr
	}
	m.sub = sub
	return nil
}

func (m *mockStorage) EnsureIndexes(_ context.Context) error { return nil }

// mockProjectStorage implements project.Storage.
type mockProjectStorage struct {
	count    int64
	countErr error
}

func (m *mockProjectStorage) Create(_ context.Context, _ *projectmodel.Project) error { return nil }
func (m *mockProjectStorage) FindByID(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
	return nil, nil
}

func (m *mockProjectStorage) FindByTenant(_ context.Context) ([]*projectmodel.Project, error) {
	return nil, nil
}
func (m *mockProjectStorage) Update(_ context.Context, _, _ *projectmodel.Project) error { return nil }
func (m *mockProjectStorage) SoftDelete(_ context.Context, _ bson.ObjectID) error     { return nil }
func (m *mockProjectStorage) CountByTenant(_ context.Context) (int64, error) {
	return m.count, m.countErr
}
func (m *mockProjectStorage) EnsureIndexes(_ context.Context) error { return nil }
func (*mockProjectStorage) UsedKeys(context.Context, []string) (map[string]bool, error) {
	return nil, nil
}

func (m *mockProjectStorage) ListAllProjects(_ context.Context) ([]*projectmodel.Project, error) {
	return nil, nil
}

// mockPublisher implements event.Publisher.
type mockPublisher struct {
	events []*eventmodel.Event
}

func (m *mockPublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.events = append(m.events, evt)
	return nil
}
func (m *mockPublisher) Close() error { return nil }

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func newTestService(t *testing.T, stor *mockStorage, projStor *mockProjectStorage, pub *mockPublisher) *service.BillingService {
	t.Helper()
	svc, err := service.New(service.Config{
		Storage:        stor,
		ProjectStorage: projStor,
		Logger:         zap.NewNop(),
		Publisher:      pub,
		Owners:         &owners{},
	})
	require.NoError(t, err)
	return svc
}

func TestBillingService_GetSubscription_ReturnsFreeTierByDefault(t *testing.T) {
	stor := &mockStorage{}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	sub, err := svc.GetSubscription(tenantCtx("t1"))
	require.NoError(t, err)
	assert.Equal(t, model.TierFree, sub.Tier)
	assert.Equal(t, "t1", sub.TenantID)
}

func TestBillingService_GetSubscription_ReturnsExisting(t *testing.T) {
	existing := &model.Subscription{
		ID:       bson.NewObjectID(),
		TenantID: "t2",
		Tier:     model.TierPro,
	}
	stor := &mockStorage{sub: existing}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	sub, err := svc.GetSubscription(tenantCtx("t2"))
	require.NoError(t, err)
	assert.Equal(t, model.TierPro, sub.Tier)
}

func TestBillingService_CheckProjectLimit_FreeTierAllowsFirst(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}
	projStor := &mockProjectStorage{count: 0}
	svc := newTestService(t, stor, projStor, &mockPublisher{})

	err := svc.CheckProjectLimit(tenantCtx("t1"))
	require.NoError(t, err)
}

func TestBillingService_CheckProjectLimit_FreeTierAllowsMany(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}
	projStor := &mockProjectStorage{count: 25}
	svc := newTestService(t, stor, projStor, &mockPublisher{})

	require.NoError(t, svc.CheckProjectLimit(tenantCtx("t1")), "personal tracker: no project cap on free")
}

func TestBillingService_CheckProjectLimit_ProTierAllowsUnlimited(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{Tier: model.TierPro}}
	projStor := &mockProjectStorage{count: 100}
	svc := newTestService(t, stor, projStor, &mockPublisher{})

	err := svc.CheckProjectLimit(tenantCtx("t1"))
	require.NoError(t, err)
}

func TestBillingService_ChangeTier_UpdatesAndPublishesEvent(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{
		ID:       bson.NewObjectID(),
		TenantID: "t1",
		Tier:     model.TierFree,
	}}
	pub := &mockPublisher{}
	svc := newTestService(t, stor, &mockProjectStorage{}, pub)

	sub, err := svc.ChangeTier(tenantCtx("t1"), model.TierPro)
	require.NoError(t, err)
	assert.Equal(t, model.TierPro, sub.Tier)
	assert.Equal(t, model.TierFree, sub.PreviousTier)
	assert.Len(t, pub.events, 1)
	assert.Equal(t, "billing.tier.changed", pub.events[0].EventType)
}

func TestBillingService_ChangeTier_InvalidTierReturnsError(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.ChangeTier(tenantCtx("t1"), model.Tier("invalid"))
	require.ErrorIs(t, err, billing.ErrInvalidTier)
}

// --- Config.Validate tests ---

func TestConfig_Validate_ReturnsErrorWhenStorageNil(t *testing.T) {
	cfg := service.Config{
		Storage:        nil,
		ProjectStorage: &mockProjectStorage{},
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		Owners:         &owners{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Storage is required")
}

func TestConfig_Validate_ReturnsErrorWhenProjectStorageNil(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		ProjectStorage: nil,
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		Owners:         &owners{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ProjectStorage is required")
}

func TestConfig_Validate_ReturnsErrorWhenLoggerNil(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		ProjectStorage: &mockProjectStorage{},
		Logger:         nil,
		Publisher:      &mockPublisher{},
		Owners:         &owners{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Logger is required")
}

func TestConfig_Validate_ReturnsErrorWhenPublisherNil(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		ProjectStorage: &mockProjectStorage{},
		Logger:         zap.NewNop(),
		Publisher:      nil,
		Owners:         &owners{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Publisher is required")
}

// --- New() tests ---

func TestNew_ReturnsErrorWhenConfigInvalid(t *testing.T) {
	// Empty config has all nil fields — Validate must reject it.
	_, err := service.New(service.Config{})
	require.Error(t, err)
}

// --- GetSubscription error-path tests ---

func TestBillingService_GetSubscription_StorageUnexpectedError(t *testing.T) {
	// findErr is not ErrSubscriptionNotFound, so the service must surface it.
	stor := &mockStorage{findErr: fmt.Errorf("mongo: connection refused")}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.GetSubscription(tenantCtx("t1"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get subscription")
}

func TestBillingService_GetSubscription_RaceCondition_CreateReturnsExists(t *testing.T) {
	// callCountStorage returns ErrSubscriptionNotFound on the first FindByTenant call
	// so the service tries to create a default subscription.  Create then returns
	// ErrSubscriptionExists (another goroutine won the race), so the service must
	// fall back to a second FindByTenant which succeeds.
	existing := &model.Subscription{
		ID:       bson.NewObjectID(),
		TenantID: "t1",
		Tier:     model.TierFree,
	}
	callCount := 0
	stor := &callCountStorage{existing: existing, callCount: &callCount}
	svc, err := service.New(service.Config{
		Storage:        stor,
		ProjectStorage: &mockProjectStorage{},
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		Owners:         &owners{},
	})
	require.NoError(t, err)

	sub, err := svc.GetSubscription(tenantCtx("t1"))
	require.NoError(t, err)
	assert.Equal(t, model.TierFree, sub.Tier)
}

func TestBillingService_GetSubscription_CreateReturnsUnexpectedError(t *testing.T) {
	stor := &mockStorage{createErr: fmt.Errorf("disk full")}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.GetSubscription(tenantCtx("t1"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create default subscription")
}

// callCountStorage is a helper that returns ErrSubscriptionNotFound on the first
// FindByTenant call and the pre-loaded existing subscription on subsequent calls.
// It is used to simulate the race-condition path where Create returns ErrSubscriptionExists.
type callCountStorage struct {
	existing  *model.Subscription
	callCount *int
}

func (c *callCountStorage) FindByTenant(_ context.Context) (*model.Subscription, error) {
	*c.callCount++
	if *c.callCount == 1 {
		return nil, billing.ErrSubscriptionNotFound
	}
	return c.existing, nil
}

func (c *callCountStorage) Create(_ context.Context, _ *model.Subscription) error {
	// Always return ErrSubscriptionExists to simulate the lost race.
	return billing.ErrSubscriptionExists
}

func (c *callCountStorage) Update(_ context.Context, sub *model.Subscription) error {
	c.existing = sub
	return nil
}

func (c *callCountStorage) EnsureIndexes(_ context.Context) error { return nil }

// --- GetTierLimits tests ---

func TestBillingService_GetTierLimits_Success(t *testing.T) {
	stor := &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	limits, err := svc.GetTierLimits(tenantCtx("t1"))
	require.NoError(t, err)
	require.NotNil(t, limits)
	// Free tier: unlimited projects (0), no autonomous planning.
	assert.Equal(t, 0, limits.MaxProjects)
	assert.False(t, limits.AutonomousPlanning)
}

func TestBillingService_GetTierLimits_GetSubscriptionFails(t *testing.T) {
	stor := &mockStorage{findErr: fmt.Errorf("storage failure")}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.GetTierLimits(tenantCtx("t1"))
	require.Error(t, err)
}

// --- CheckProjectLimit error-path tests ---

func TestBillingService_CheckProjectLimit_GetSubscriptionFails(t *testing.T) {
	stor := &mockStorage{findErr: fmt.Errorf("storage failure")}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	err := svc.CheckProjectLimit(tenantCtx("t1"))
	require.Error(t, err)
}

// --- ChangeTier error-path tests ---

func TestBillingService_ChangeTier_GetSubscriptionFails(t *testing.T) {
	stor := &mockStorage{findErr: fmt.Errorf("storage failure")}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.ChangeTier(tenantCtx("t1"), model.TierPro)
	require.Error(t, err)
}

func TestBillingService_ChangeTier_UpdateFails(t *testing.T) {
	stor := &mockStorage{
		sub: &model.Subscription{
			ID:       bson.NewObjectID(),
			TenantID: "t1",
			Tier:     model.TierFree,
		},
		updateErr: fmt.Errorf("write conflict"),
	}
	svc := newTestService(t, stor, &mockProjectStorage{}, &mockPublisher{})

	_, err := svc.ChangeTier(tenantCtx("t1"), model.TierPro)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "change tier")
}

// --- CountProjects tests ---

func TestBillingService_CountProjects_DelegatesToProjectStorage(t *testing.T) {
	projStor := &mockProjectStorage{count: 42}
	svc := newTestService(t, &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}, projStor, &mockPublisher{})

	n, err := svc.CountProjects(tenantCtx("t1"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), n)
}

func TestBillingService_CountProjects_ReturnsStorageError(t *testing.T) {
	projStor := &mockProjectStorage{countErr: fmt.Errorf("db error")}
	svc := newTestService(t, &mockStorage{sub: &model.Subscription{Tier: model.TierFree}}, projStor, &mockPublisher{})

	_, err := svc.CountProjects(tenantCtx("t1"))
	require.Error(t, err)
}

func TestConfig_Validate_MissingOwners(t *testing.T) {
	cfg := service.Config{Storage: &mockStorage{}, ProjectStorage: &mockProjectStorage{}, Logger: zap.NewNop(), Publisher: &mockPublisher{}}
	require.ErrorContains(t, cfg.Validate(), "Owners is required")
}
