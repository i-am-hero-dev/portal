//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/billing/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// BillingStorageSuite runs integration tests for billing MongoStorage against
// a real MongoDB instance managed via dockertest.
type BillingStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	storage        *storage.MongoStorage
}

func (s *BillingStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_billing")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.storage = storage.NewMongoStorage(ses, zap.NewNop())
	err = s.storage.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *BillingStorageSuite) TearDownSuite() {
	if s.ses != nil {
		_ = s.ses.Client().Disconnect(context.Background())
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

// TearDownTest clears the subscriptions collection between tests so each test
// starts with a clean slate without restarting the container.
func (s *BillingStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("subscriptions").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
}

func TestBillingStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(BillingStorageSuite))
}

// tenantCtx returns a context carrying the given tenant ID, used to satisfy
// the tenant isolation middleware expected by storage methods.
func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func (s *BillingStorageSuite) TestCreate_And_FindByTenant() {
	ctx := tenantCtx("billing-create")

	sub := &model.Subscription{
		TenantID: "billing-create",
		Tier:     model.TierFree,
	}

	s.NoError(s.storage.Create(ctx, sub))
	s.False(sub.ID.IsZero())
	s.False(sub.CreatedAt.IsZero())

	found, err := s.storage.FindByTenant(ctx)
	s.NoError(err)
	s.Equal(model.TierFree, found.Tier)
	s.Equal("billing-create", found.TenantID)
}

func (s *BillingStorageSuite) TestUpdate() {
	ctx := tenantCtx("billing-update")

	sub := &model.Subscription{
		TenantID: "billing-update",
		Tier:     model.TierFree,
	}
	s.Require().NoError(s.storage.Create(ctx, sub))

	sub.PreviousTier = model.TierFree
	sub.Tier = model.TierPro
	s.NoError(s.storage.Update(ctx, sub))

	found, err := s.storage.FindByTenant(ctx)
	s.NoError(err)
	s.Equal(model.TierPro, found.Tier)
	s.Equal(model.TierFree, found.PreviousTier)
}

func (s *BillingStorageSuite) TestCrossTenantIsolation() {
	ctxA := tenantCtx("billing-iso-a")
	ctxB := tenantCtx("billing-iso-b")

	s.Require().NoError(s.storage.Create(ctxA, &model.Subscription{
		TenantID: "billing-iso-a",
		Tier:     model.TierPro,
	}))

	_, err := s.storage.FindByTenant(ctxB)
	s.ErrorIs(err, billing.ErrSubscriptionNotFound)
}

func (s *BillingStorageSuite) TestUniqueTenantConstraint() {
	ctx := tenantCtx("billing-unique")

	s.Require().NoError(s.storage.Create(ctx, &model.Subscription{
		TenantID: "billing-unique",
		Tier:     model.TierFree,
	}))

	err := s.storage.Create(ctx, &model.Subscription{
		TenantID: "billing-unique",
		Tier:     model.TierPro,
	})
	s.Error(err)

	var domainErr *errx.Error
	s.ErrorAs(err, &domainErr)
	s.Equal(errx.KindConflict, domainErr.Kind())
}

func (s *BillingStorageSuite) TestUpdate_NonExistentID() {
	ctx := tenantCtx("billing-update-nonexistent")

	sub := &model.Subscription{
		ID:       bson.NewObjectID(),
		TenantID: "billing-update-nonexistent",
		Tier:     model.TierPro,
	}

	err := s.storage.Update(ctx, sub)
	s.ErrorIs(err, billing.ErrSubscriptionNotFound)
}
