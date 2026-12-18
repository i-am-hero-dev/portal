package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/apps/metrics"
	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	taskstore "iamhero.dev/internal/task/storage"
	thoughtsvc "iamhero.dev/internal/thought/service"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/mg"
	staticfs "iamhero.dev/static"
)

// hubBase is what NewHub needs first and everything after it builds on: the
// pages service (its own host is wired before any hub middleware), the Redis
// client and the event publishers.
type hubBase struct {
	pageSvc     *page.Service
	rdb         *redis.Client
	publisher   event.Publisher
	wmPublisher *event.WatermillPublisher // nil when events fall back to the noop publisher
}

// startHub registers the global middleware, the static and probe routes, and
// opens Redis. The order is the one NewHub always had: the agent pages host
// goes first because it skips every hub middleware that follows.
func startHub(app *fiber.App, log *zap.Logger, cfg *config.Config, mongoSession *mg.Session) (*hubBase, error) {
	app.Use(fiberzap.New(log))
	// MongoDB goes with the other shared clients, after the drain and not at all
	// when the drain failed (the process exit releases it).
	onShutdown(app, log, phaseData, "mongodb", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return mongoSession.Client().Disconnect(ctx)
	})
	app.Use(planFor(app, log).track)                       // what a shutdown past its deadline was still serving
	pageSvc, err := wirePages(app, cfg, mongoSession, log) // first: agent HTML on its own host skips every hub middleware below
	if err != nil {
		return nil, err
	}
	app.Use(capBodies)       // 6 MB everywhere but the page upload
	app.Use(securityHeaders) // nosniff, frame-ancestors, referrer policy
	if cfg.Pages.Enabled() {
		app.Use(allowPageFrames(cfg.Pages.BaseURL, cfg.Pages.PublicBaseURL))
	}
	app.Use(exactMetricsPath)                  // only the lowercase /metrics exists
	app.Use(versionHeader)                     // stale-tab reload after a deploy, hub_version.go
	app.Use(sameOriginWrites(cfg.App.BaseURL)) // cookie writes must be same-origin
	app.Use(firstVisit(cfg))                   // where a visitor came from, for the sign-up record

	// Static assets (compiled CSS, images, etc.) — embedded in binary via embed.FS
	app.Get("/static/*", static.New("", static.Config{
		FS: staticfs.FS,
	}))

	app.Get("/healthz", healthHandler)
	app.Get("/version", versionHandler) // /ready registered below after Redis init
	app.Get("/metrics", metrics.Handler())

	// Public landing page, robots.txt, and root-level static files (favicon, etc.)
	registerPublicRoutes(app)

	// Redis client for session/state/magic-link
	rdbOpts, err := redis.ParseURL(cfg.Redis.URI)
	if err != nil {
		return nil, fmt.Errorf("parse redis URL: %w", err)
	}
	rdb := redis.NewClient(rdbOpts)

	onShutdown(app, log, phaseData, "redis client", func() error {
		log.Info("closing redis client")
		return rdb.Close()
	})

	// Readiness probe — checks MongoDB and Redis connectivity
	app.Get("/ready", readyHandler(mongoSession.Client(), rdb))

	// Event publisher — use Watermill (Redis Streams) when available, fall back to noop.
	publisher, wmPublisher := newPublisher(app, rdb, log)
	return &hubBase{pageSvc: pageSvc, rdb: rdb, publisher: publisher, wmPublisher: wmPublisher}, nil
}

// ensureTaskIndexes creates the task indexes, including the recovery ones.
func ensureTaskIndexes(ctx context.Context, taskStorage *taskstore.MongoStorage) error {
	if err := taskStorage.EnsureIndexes(ctx); err != nil {
		return fmt.Errorf("ensure task indexes: %w", err)
	}
	if err := taskStorage.EnsureRecoveryIndexes(ctx); err != nil {
		return fmt.Errorf("ensure task recovery indexes: %w", err)
	}
	return nil
}

// wireAgentSide wires the thought, agent, planning and plan review domains.
// Planning and plan review are optional (they need Temporal) and are hung on
// the agent result when it exists.
func wireAgentSide(
	startupCtx context.Context,
	mongoSession *mg.Session,
	billSvc billing.Service,
	ents entitlements.Checker,
	taskSvc task.Service,
	temporalClient client.Client,
	publisher event.Publisher,
	taskStorage task.Storage,
	projStorage project.Storage,
	log *zap.Logger,
) (*thoughtsvc.ThoughtService, *agentResult, error) {
	thoughtSvc, thErr := wireThoughtDomain(startupCtx, mongoSession, publisher, log)
	if thErr != nil {
		return nil, nil, thErr
	}
	agentRes, agErr := wireAgentDomain(startupCtx, mongoSession, publisher, taskStorage, projStorage, log)
	if agErr != nil {
		return nil, nil, agErr
	}

	// Planning service — optional, requires Temporal client.
	planningSvc, planErr := wirePlanningDomain(startupCtx, mongoSession, billSvc, ents, taskSvc, temporalClient, publisher, log)
	if planErr != nil {
		return nil, nil, planErr
	}
	if agentRes != nil {
		agentRes.planningSvc = planningSvc
	}

	// Plan review service — optional, requires planning domain.
	planReviewSvc, prErr := wirePlanReviewDomain(startupCtx, mongoSession, taskSvc, temporalClient, publisher, log)
	if prErr != nil {
		return nil, nil, prErr
	}
	if agentRes != nil {
		agentRes.planReviewSvc = planReviewSvc
	}
	return thoughtSvc, agentRes, nil
}
