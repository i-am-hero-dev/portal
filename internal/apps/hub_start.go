package apps

import (
	"context"
	"errors"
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
	"iamhero.dev/pkg/redisstat"
	"iamhero.dev/pkg/stall"
	staticfs "iamhero.dev/static"
)

// hubBase is what NewHub needs first and everything after it builds on: the
// pages service (its own host is wired before any hub middleware), the Redis
// client and the event publishers.
type hubBase struct {
	pageSvc     *page.Service
	rdb         *redis.Client
	streams     *redis.Client // only for the event listeners, see openRedis
	publisher   event.Publisher
	wmPublisher *event.WatermillPublisher // nil when events fall back to the noop publisher
}

// startHub registers the global middleware, the static and probe routes, and
// opens Redis. The order is the one NewHub always had: the agent pages host
// goes first because it skips every hub middleware that follows.
func startHub(app *fiber.App, log *zap.Logger, cfg *config.Config, mongoSession *mg.Session) (*hubBase, error) {
	pauses := stall.Start()
	onShutdown(app, log, phaseData, "scheduling watch", func() error {
		pauses.Stop()
		return nil
	})
	app.Use(fiberzap.New(log, pauses))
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
	rdb, streams, err := openRedis(app, cfg.Redis.URI, log)
	if err != nil {
		return nil, err
	}

	// Readiness probe — checks MongoDB and Redis connectivity
	app.Get("/ready", readyHandler(mongoSession.Client(), rdb))

	// Event publisher — use Watermill (Redis Streams) when available, fall back to noop.
	publisher, wmPublisher := newPublisher(app, rdb, log)
	return &hubBase{pageSvc: pageSvc, rdb: rdb, streams: streams, publisher: publisher, wmPublisher: wmPublisher}, nil
}

// streamConns is the connection limit of the event listeners: more than one
// for each of the topics they read (about 40).
const streamConns = 100

// events is where the hub reads the events it publishes, nil when it publishes none.
func (b *hubBase) events() *redis.Client {
	if b.wmPublisher == nil {
		return nil
	}
	return b.streams
}

// openRedis opens the client the requests use and a second one for the event
// listeners. Each listener keeps a connection waiting for its topic; on a
// machine with few cores that is more than a whole default pool, and requests
// would find none left.
func openRedis(app *fiber.App, uri string, log *zap.Logger) (rdb, streams *redis.Client, err error) {
	opts, err := redis.ParseURL(uri)
	if err != nil {
		return nil, nil, fmt.Errorf("parse redis URL: %w", err)
	}
	streamOpts := *opts
	streamOpts.PoolSize = streamConns
	rdb, streams = redis.NewClient(opts), redis.NewClient(&streamOpts)
	rdb.AddHook(redisstat.Hook{}) // redis_ops and redis in the access log
	onShutdown(app, log, phaseData, "redis clients", func() error {
		log.Info("closing redis clients")
		return errors.Join(streams.Close(), rdb.Close())
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		// Nobody could sign in. No hub comes of this, so its shutdown never runs.
		return nil, nil, errors.Join(fmt.Errorf("reach redis: %w", err), streams.Close(), rdb.Close())
	}
	return rdb, streams, nil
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
