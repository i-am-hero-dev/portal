// Package main — watchdog.go registers the session watchdog: every minute it
// estimates which sessions holding a task went silent and records one stall
// episode, and one push, per stall.
package main

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	agentsvc "iamhero.dev/internal/agentevent/service"
	agentstore "iamhero.dev/internal/agentevent/storage"
	agenttemporal "iamhero.dev/internal/agentevent/temporal"
	"iamhero.dev/internal/apps/config"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	pushwiring "iamhero.dev/internal/push/wiring"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// projectLimits reads every project's stuck limit once per sweep.
type projectLimits struct{ s *projectstore.MongoStorage }

func (p projectLimits) Snapshot(ctx context.Context) (func(tenantID, projectKey string) time.Duration, error) {
	all, err := p.s.ListAllProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return limitLookup(all), nil
}

// limitLookup maps (tenant, project key) to the project's silence limit; an
// unknown project gets the default.
func limitLookup(all []*projectmodel.Project) func(string, string) time.Duration {
	m := make(map[string]time.Duration, len(all))
	for _, pr := range all {
		m[pr.TenantID+"|"+pr.Key] = model.StuckAfterFor(pr.Settings.StuckAfterMinutes)
	}
	return func(tenantID, key string) time.Duration {
		if d, ok := m[tenantID+"|"+key]; ok {
			return d
		}
		return model.DefaultStuckAfter
	}
}

// holdsAt reads a tenant's task holds for the sweep, which has no request
// context and so names the tenant itself.
type holdsAt struct{ s *taskstore.MongoStorage }

func (c holdsAt) TaskHolds(ctx context.Context, tenantID string, ids []bson.ObjectID) (map[bson.ObjectID]taskmodel.Hold, error) {
	return c.s.TaskHolds(tenant.Set(ctx, tenantID), ids)
}

// runnersSeen reads every tenant's runners once per sweep.
type runnersSeen struct{ s *runnerstore.MongoStorage }

func (r runnersSeen) RunnersSeen(ctx context.Context) (map[string]map[string]time.Time, error) {
	all, err := r.s.FindAllActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	return runnermodel.SeenByTenant(all), nil
}

// wireWatchdog registers the sweep workflow and its activity and creates the
// schedule. With web push off the sweep still records episodes (the Sessions
// page shows them) and only skips the push.
func wireWatchdog(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, opened func(ctx context.Context, tenantID string), log *zap.Logger) error {
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return fmt.Errorf("watchdog push: %w", err)
	}
	stalls := agentstore.NewStallStorage(ses)
	if err = stalls.EnsureIndexes(ctx); err != nil {
		return fmt.Errorf("watchdog indexes: %w", err)
	}
	wd, err := agentsvc.NewWatchdog(agentsvc.WatchdogConfig{
		Hosted: runnerstore.NewSessionStore(ses).HostedStalls, Stalls: stalls, Thresholds: projectLimits{projectstore.NewMongoStorage(ses, log)},
		Owners: tenantOwners{tenantstorage.New(ses)}, Push: pushSvc, Holds: holdsAt{taskstore.NewMongoStorage(ses, log)}, Machines: runnersSeen{runnerstore.NewMongoStorage(ses)}, Log: log.Named("watchdog"),
	})
	if err != nil {
		return err
	}
	wd.OnOpened(opened)
	agenttemporal.Register(w, wd, log.Named("watchdog"))
	if err = agenttemporal.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("session watchdog registered", zap.Bool("push", pushSvc.Enabled()))
	return nil
}
