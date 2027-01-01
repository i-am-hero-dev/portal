// Package main — limitwarn.go registers the weekly-limit warning sweep: every
// ten minutes it forecasts each Claude profile and pushes the owner once per
// profile per window when the limit may run out before it resets.
package main

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	claudestore "iamhero.dev/internal/claudelimits/storage"
	"iamhero.dev/internal/limitwarn"
	limitstore "iamhero.dev/internal/limitwarn/storage"
	pushwiring "iamhero.dev/internal/push/wiring"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// allRunners lists every tenant's active runners: the sweep has no session.
type allRunners struct{ s *runnerstore.MongoStorage }

func (a allRunners) ListAll(ctx context.Context) ([]*runnermodel.Runner, error) {
	return a.s.FindAllActive(ctx)
}

// tenantOwners finds the user a tenant's warnings are pushed to: its owner.
type tenantOwners struct{ s *tenantstorage.Mongo }

func (o tenantOwners) OwnerOf(ctx context.Context, tenantID string) (string, error) {
	id, err := bsonID(tenantID)
	if err != nil {
		return "", err
	}
	t, err := o.s.Get(ctx, id)
	if err != nil {
		return "", fmt.Errorf("find tenant: %w", err)
	}
	return t.OwnerID.Hex(), nil
}

// wireLimitWarn registers the sweep workflow and its activity and creates the
// schedule. With web push off the activity finishes at once and sends nothing.
func wireLimitWarn(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) error {
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return fmt.Errorf("limit warning push: %w", err)
	}
	pushes := limitstore.New(ses)
	if err = pushes.EnsureIndexes(ctx); err != nil {
		return fmt.Errorf("limit warning push state: %w", err)
	}
	svc := &limitwarn.Service{
		All: allRunners{runnerstore.NewMongoStorage(ses)}, Samples: claudestore.New(ses), Pushes: pushes,
		Owners: tenantOwners{tenantstorage.New(ses)}, Push: pushSvc, Log: log.Named("limitwarn"), Now: utc.Now,
	}
	limitwarn.Register(w, svc)
	if err = limitwarn.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("limit warning sweep registered", zap.Bool("push", pushSvc.Enabled()))
	return nil
}

// bsonID parses a tenant id (hex) from a runner document.
func bsonID(hex string) (bson.ObjectID, error) {
	id, err := bson.ObjectIDFromHex(hex)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("tenant id %q: %w", hex, err)
	}
	return id, nil
}
