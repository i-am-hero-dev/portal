package main

import (
	"fmt"

	"go.uber.org/zap"

	billingsvc "iamhero.dev/internal/billing/service"
	billingstore "iamhero.dev/internal/billing/storage"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
)

// newPlans is the plan source of the waiter: the same rules as in the hub, a
// shared tenant is on its owner's plan.
func newPlans(ses *mg.Session, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*billingsvc.BillingService, error) {
	owners, err := tenantservice.New(tenantstorage.New(ses))
	if err != nil {
		return nil, fmt.Errorf("init tenants for plans: %w", err)
	}
	return billingsvc.New(billingsvc.Config{
		Storage: billingstore.NewMongoStorage(ses, log), ProjectStorage: projects, Publisher: pub, Logger: log, Owners: owners,
	})
}
